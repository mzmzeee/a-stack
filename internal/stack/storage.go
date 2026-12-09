package stack

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type StorageStatus struct {
	ReceiptCount          int64  `json:"receipt_count"`
	ExpiredOperationCount int64  `json:"expired_operation_count"`
	NextReceiptExpiryAt   string `json:"next_receipt_expiry_at,omitempty"`
	DatabaseID            string `json:"database_id"`
	DatabaseBytes         int64  `json:"database_bytes"`
	WALBytes              int64  `json:"wal_bytes"`
	SHMBytes              int64  `json:"shm_bytes"`
	// FreeBytes is the free space of the database's file system, measured at
	// most diskCheckInterval ago. It is absent when it cannot be measured.
	FreeBytes *uint64 `json:"free_bytes,omitempty"`
	// FreeInFileBytes is the size of the free pages inside the database file.
	// SQLite reuses them but never gives them back to the file system; a
	// backup and a restore do (Note says so when they are a quarter or more).
	FreeInFileBytes int64  `json:"free_in_file_bytes"`
	Note            string `json:"note,omitempty"`
	LowDisk         bool   `json:"low_disk,omitempty"`
	Warning         string `json:"warning,omitempty"`
}

func (s *Store) Status() (StorageStatus, error) {
	status := StorageStatus{DatabaseID: s.id}
	if err := s.db.QueryRow("SELECT (SELECT count(*) FROM operation_receipts),(SELECT count(*) FROM expired_operations)").Scan(&status.ReceiptCount, &status.ExpiredOperationCount); err != nil {
		return status, storageError(err)
	}

	if next := s.nextReceiptExpiry.Load(); next != 0 {
		status.NextReceiptExpiryAt = time.Unix(next, 0).UTC().Format(time.RFC3339)
	}

	for suffix, target := range map[string]*int64{"": &status.DatabaseBytes, "-wal": &status.WALBytes, "-shm": &status.SHMBytes} {
		info, err := os.Stat(s.path + suffix)
		if os.IsNotExist(err) && suffix != "" {
			continue
		}

		if err != nil {
			return status, storageError(err)
		}

		*target = info.Size()
	}

	if err := s.db.QueryRow("SELECT freelist_count*page_size FROM pragma_freelist_count,pragma_page_size").Scan(&status.FreeInFileBytes); err != nil {
		return status, storageError(err)
	}

	if status.FreeInFileBytes > 0 && status.FreeInFileBytes*4 >= status.DatabaseBytes {
		status.Note = "a quarter or more of state.db is free pages, which SQLite reuses; to make the file smaller, write a backup with storage backup and restore it"
	}

	if free, err := s.disk.get(s.path); err == nil {
		status.FreeBytes = &free
		if free < LowDiskBytes {
			status.LowDisk = true
			status.Warning = "less than 1 GiB of disk space is free for the a-stack state; free some space, because a-stack never deletes retained data"
		}
	}

	return status, nil
}

// backupCopying, when set by a test, runs just before a backup copies the
// database.
var backupCopying func()

// Backup is SQLite VACUUM INTO, followed by integrity checking and fsync. The
// private destination must not exist. This maintenance operation changes no
// domain records; retry with an existing destination conflicts, never overwrites.
func (s *Store) Backup(ctx context.Context, token, destination string) (StorageStatus, error) {
	empty := StorageStatus{}
	if !filepath.IsAbs(destination) {
		return empty, failure("invalid_input", "backup destination must be a new absolute filename")
	}

	parent := filepath.Dir(destination)

	err := checkPrivateDirectory(parent)
	if err != nil {
		return empty, failure("invalid_input", "create a private backup directory first")
	}

	resolvedParent, err := ResolvePath(parent)
	if err != nil {
		return empty, storageError(err)
	}

	resolvedState, err := ResolvePath(filepath.Dir(s.path))
	if err != nil {
		return empty, storageError(err)
	}

	relative, err := filepath.Rel(resolvedState, resolvedParent)
	if err != nil || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))) {
		return empty, failure("invalid_input", "backups must be outside application state")
	}

	if _, err = os.Lstat(destination); err == nil {
		return empty, failure("conflict", "backup destination already exists")
	} else if !os.IsNotExist(err) {
		return empty, storageError(err)
	}

	p, err := authenticate(ctx, s.db, token)
	if err != nil {
		return empty, err
	}

	if p.Kind != OperatorCapability || p.SessionID != "" {
		return empty, failure("forbidden", "service-wide Operator credential required")
	}

	f, err := os.CreateTemp(parent, ".a-stack-backup-*")
	if err != nil {
		return empty, storageError(err)
	}

	staging := f.Name()
	defer func() { f.Close(); os.Remove(staging) }()

	if backupCopying != nil {
		backupCopying()
	}

	// The copy reads a WAL snapshot on its own read-only handle, so the
	// service's one connection keeps serving hooks, mail and Tasks meanwhile.

	source, err := sql.Open("sqlite3", fileURI(s.path)+"?mode=ro&_busy_timeout=5000")
	if err == nil {
		_, err = source.ExecContext(ctx, "VACUUM main INTO ?", staging)
		err = errors.Join(err, source.Close())
	}

	if err != nil {
		return empty, storageError(err)
	}

	backup, err := sql.Open("sqlite3", fileURI(staging)+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		return empty, storageError(err)
	}

	var integrity string

	err = backup.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity)
	err = errors.Join(err, backup.Close())
	if err == nil && integrity != "ok" {
		err = errors.New("backup integrity check failed")
	}

	if err == nil {
		err = f.Sync()
	}

	if err != nil {
		return empty, storageError(err)
	}

	// Publish only a complete, checked snapshot, and never clobber a prior one.
	if err = os.Link(staging, destination); errors.Is(err, os.ErrExist) {
		return empty, failure("conflict", "backup destination already exists")
	} else if err != nil {
		return empty, storageError(err)
	}

	if err = syncDir(parent); err != nil {
		return empty, err
	}

	info, err := f.Stat()
	if err != nil {
		return empty, storageError(err)
	}

	return StorageStatus{DatabaseID: s.id, DatabaseBytes: info.Size()}, nil
}

type backupRequest struct {
	Destination string `json:"destination"`
}

func (s *Service) storageHTTP(w http.ResponseWriter, r *http.Request, token string, p Principal) bool {
	switch r.URL.Path {
	case "/v1/storage":
		if r.Method != http.MethodGet {
			writeError(w, failure("invalid_input", "GET required"))
		} else if err := operator(p); err != nil {
			writeError(w, err)
		} else if status, err := s.Store.Status(); err != nil {
			writeError(w, err)
		} else {
			writeJSON(w, http.StatusOK, map[string]any{"data": status})
		}
	case "/v1/storage/backup":
		if err := operator(p); err != nil {
			writeError(w, err)
		} else {
			postJSON(w, r, func(q backupRequest) (any, error) { return s.Store.Backup(r.Context(), token, q.Destination) })
		}
	default:
		return false
	}

	return true
}
