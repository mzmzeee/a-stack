package stack

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	schemaVersion = 17
	applicationID = 0x4153544b
	migration1    = `
CREATE TABLE metadata (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID;
CREATE TABLE capabilities (
 token_hash TEXT PRIMARY KEY,
 kind TEXT NOT NULL CHECK(kind IN ('operator','agent','browser')),
 subject_id TEXT NOT NULL,
 session_id TEXT NOT NULL,
 CHECK ((kind='operator' AND session_id='') OR (kind!='operator' AND session_id!=''))
) WITHOUT ROWID;
CREATE INDEX capabilities_subject ON capabilities(kind,subject_id);
CREATE TABLE operation_receipts (
 actor TEXT NOT NULL, operation_id TEXT NOT NULL,
 name TEXT NOT NULL, scope TEXT NOT NULL, digest TEXT NOT NULL,
 resource_id TEXT NOT NULL, revision INTEGER NOT NULL,
 outcome TEXT NOT NULL, body_ref TEXT NOT NULL, received_at TEXT NOT NULL,
 PRIMARY KEY(actor,operation_id)
) WITHOUT ROWID;
`
)

// backupBeforeMigration copies the database at schema version to
// state.db.pre-vN with VACUUM INTO before a migration changes it. It never
// replaces an earlier copy: the next one is state.db.pre-vN.2, and so on.
//
// A start that fails after the copy, and is tried again, reuses it. Each copy
// gets the modification time of the database it was made from, after the WAL
// is folded into the file, so a later change to the database means a new
// copy. The copy is written under a temporary name and renamed when it is
// complete, so a crash never leaves a cut-off copy under the final name.
func (s *Store) backupBeforeMigration(ctx context.Context, version int) (string, error) {
	var busy, frames, moved int
	folded := s.db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &moved) == nil && busy == 0

	source, err := os.Stat(s.path)
	if err != nil {
		return "", storageError(err)
	}

	var id string
	if err = s.db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='database_id'").Scan(&id); err != nil {
		return "", storageError(err)
	}

	base := s.path + ".pre-v" + strconv.Itoa(version)

	var (
		name    string
		lookErr error // the last error other than a missing name
	)

	for n := 1; n <= 100; n++ {
		next := base
		if n > 1 {
			next += "." + strconv.Itoa(n)
		}

		info, err := os.Lstat(next)
		if errors.Is(err, os.ErrNotExist) {
			if name == "" {
				name = next
			}
		} else if err == nil && folded && info.Mode().IsRegular() && info.ModTime().Equal(source.ModTime()) && copyOf(ctx, next, version, id) {
			if err = s.migrationSpace(source.Size(), version, false); err != nil {
				return "", err
			}

			return next, nil
		} else if err != nil {
			lookErr = err
		}
	}

	cannot := failure("storage_unavailable", fmt.Sprintf("cannot write %s.pre-v%d, the backup before the schema migration; check free space and permissions in the state directory", filepath.Base(s.path), version))
	if name == "" && lookErr == nil {
		return "", failure("storage_unavailable", fmt.Sprintf("cannot write %s.pre-v%d, the backup before the schema migration: it and 99 numbered copies exist already; move old copies out of the state directory and start a-stack again", filepath.Base(s.path), version))
	}

	if name == "" {
		storageLog.write("", lookErr)
		return "", cannot
	}

	if err = s.migrationSpace(source.Size(), version, true); err != nil {
		return "", err
	}

	// Only one serve holds the state directory, so a temporary file left
	// there belongs to an earlier start that stopped.
	tmp := base + ".tmp"
	os.Remove(tmp)
	os.Remove(tmp + "-journal")

	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		storageLog.write("", err)
		return "", cannot
	}

	// VACUUM INTO accepts the empty file, which keeps the owner-only mode.
	_, err = s.db.ExecContext(ctx, "VACUUM main INTO ?", tmp)
	if err == nil {
		err = f.Sync()
	}

	if closeErr := f.Close(); err == nil {
		err = closeErr
	}

	if err == nil {
		err = os.Chtimes(tmp, source.ModTime(), source.ModTime())
	}

	if err == nil {
		err = Rename(tmp, name)
	}

	// syncDir logs its own cause.
	if err == nil && syncDir(filepath.Dir(s.path)) == nil {
		return name, nil
	}

	if err != nil {
		storageLog.write("", err)
	}

	os.Remove(tmp)

	return "", cannot
}

// copyOf reports whether the file at name is an a-stack database at schema
// version with the database ID id.
func copyOf(ctx context.Context, name string, version int, id string) bool {
	db, err := sql.Open("sqlite3", fileURI(name)+"?mode=ro")
	if err != nil {
		return false
	}
	defer db.Close()
	var v, app int
	var got string
	return db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v) == nil && v == version &&
		db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&app) == nil && app == applicationID &&
		db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='database_id'").Scan(&got) == nil && got == id
}

// migrationSpace refuses a migration from version while the state directory
// has less free space than it needs. The migrations rebuild the Task text and
// mail tables (schema 8) and the mail table (schema 9), which hold most of the
// data. Each rebuild goes into the WAL, and the checkpoint grows the file by
// one rebuild, because the second one reuses the pages that the first freed.
// So the migration needs up to twice the database size from schema 8, three
// times from schema 7 or older, and the copy, unless reused, once more. When
// the free space cannot be measured, the migration tries anyway.
func (s *Store) migrationSpace(size int64, version int, withCopy bool) error {
	need := 2 * uint64(size)
	if version < 8 {
		need += uint64(size)
	}

	if withCopy {
		need += uint64(size)
	}

	free, err := s.disk.get(s.path)
	if err != nil || free >= need {
		return nil
	}

	mb := func(n uint64) string { return strconv.FormatUint((n+999_999)/1_000_000, 10) + " MB" }

	return failure("storage_unavailable", fmt.Sprintf("the schema migration of %s needs about %s of free space in the state directory (for a copy of the database and to rebuild its tables), but only %s is free; free some space and start a-stack again", filepath.Base(s.path), mb(need), mb(free)))
}

func sqliteSupported(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return false
	}

	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil {
			return false
		}

		n[i] = v
	}

	for i, v := range [3]int{3, 51, 3} {
		if n[i] > v {
			return true
		}

		if n[i] < v {
			return false
		}
	}

	return true
}

// migration8 keeps Task texts and Task mail in rowid tables. A WITHOUT ROWID
// table stores a row of more than about 1 KB on its own 4 KB overflow page; a
// rowid table keeps rows of up to about 4 KB in the table page. The foreign key
// of a mention now uses the primary key of its message, and a trigger checks
// that the mention names the message's Task, which the composite foreign key
// did before. So mail_messages needs no UNIQUE(id,task_id) index any more.
// task_content_task keeps only task_id, which is all the foreign key check of
// a Task needs: every read finds a text by its ID.
const migration8 = `
CREATE TABLE task_content_v8(id TEXT PRIMARY KEY NOT NULL,task_id TEXT NOT NULL REFERENCES tasks(id),kind TEXT NOT NULL,body TEXT NOT NULL,actor_id TEXT NOT NULL REFERENCES agents(id),received_at TEXT NOT NULL);
INSERT INTO task_content_v8 SELECT id,task_id,kind,body,actor_id,received_at FROM task_content ORDER BY task_id,received_at;
DROP TABLE task_content;
ALTER TABLE task_content_v8 RENAME TO task_content;
CREATE INDEX task_content_task ON task_content(task_id);
CREATE TABLE mail_messages_v8(
 id TEXT PRIMARY KEY NOT NULL, task_id TEXT NOT NULL REFERENCES tasks(id), sequence INTEGER NOT NULL CHECK(sequence>0),
 sender_id TEXT NOT NULL REFERENCES agents(id), received_at TEXT NOT NULL, body TEXT NOT NULL,
 UNIQUE(task_id,sequence)
);
INSERT INTO mail_messages_v8 SELECT id,task_id,sequence,sender_id,received_at,body FROM mail_messages ORDER BY task_id,sequence;
CREATE TABLE mail_mentions_v8(
 message_id TEXT NOT NULL REFERENCES mail_messages(id), task_id TEXT NOT NULL, recipient_id TEXT NOT NULL REFERENCES agents(id),
 notice_state TEXT NOT NULL CHECK(notice_state IN ('pending','submitting','submitted','uncertain','suppressed','self')),
 state_at TEXT NOT NULL,
 PRIMARY KEY(message_id,recipient_id)
) WITHOUT ROWID;
INSERT INTO mail_mentions_v8 SELECT message_id,task_id,recipient_id,notice_state,state_at FROM mail_mentions;
DROP TABLE mail_mentions;
DROP TABLE mail_messages;
ALTER TABLE mail_messages_v8 RENAME TO mail_messages;
ALTER TABLE mail_mentions_v8 RENAME TO mail_mentions;
CREATE INDEX mail_mentions_pending ON mail_mentions(notice_state,recipient_id,message_id);
CREATE INDEX mail_mentions_membership ON mail_mentions(task_id,recipient_id,notice_state,message_id);
CREATE TRIGGER mail_mentions_task BEFORE INSERT ON mail_mentions
 WHEN NEW.task_id IS NOT (SELECT task_id FROM mail_messages WHERE id=NEW.message_id)
 BEGIN SELECT RAISE(ABORT,'FOREIGN KEY constraint failed'); END;
CREATE TRIGGER mail_mentions_task_change BEFORE UPDATE OF message_id,task_id ON mail_mentions
 WHEN NEW.task_id IS NOT (SELECT task_id FROM mail_messages WHERE id=NEW.message_id)
 BEGIN SELECT RAISE(ABORT,'FOREIGN KEY constraint failed'); END;
`

// migration9 adds the standing orders of a Workspace and lets the Operator
// send Task mail.
//
// workspace_orders keeps plain text that the Operator writes and every Agent
// of the Workspace reads. A Workspace without a row has no orders at revision
// 1, so the first set expects revision 1. A rowid table keeps a text of up to
// MaxOrdersBytes in its table page.
//
// mail_messages is rebuilt as migration6 rebuilt task_history: a message has
// a sender_kind, and an Operator message has no sender_id, because the
// Operator is no Agent. Agent mail keeps its sender. The triggers of
// mail_mentions name mail_messages, so they go while the table is replaced.
const migration9 = `
CREATE TABLE workspace_orders(workspace_id TEXT PRIMARY KEY NOT NULL REFERENCES workspaces(id), body TEXT NOT NULL, revision INTEGER NOT NULL CHECK(revision>1), updated_at TEXT NOT NULL);
DROP TRIGGER mail_mentions_task;
DROP TRIGGER mail_mentions_task_change;
CREATE TABLE mail_messages_v9(
 id TEXT PRIMARY KEY NOT NULL, task_id TEXT NOT NULL REFERENCES tasks(id), sequence INTEGER NOT NULL CHECK(sequence>0),
 sender_kind TEXT NOT NULL DEFAULT 'agent', sender_id TEXT REFERENCES agents(id), received_at TEXT NOT NULL, body TEXT NOT NULL,
 UNIQUE(task_id,sequence),
 CHECK((sender_kind='agent' AND sender_id IS NOT NULL) OR (sender_kind='operator' AND sender_id IS NULL))
);
INSERT INTO mail_messages_v9(id,task_id,sequence,sender_kind,sender_id,received_at,body) SELECT id,task_id,sequence,'agent',sender_id,received_at,body FROM mail_messages ORDER BY task_id,sequence;
DROP TABLE mail_messages;
ALTER TABLE mail_messages_v9 RENAME TO mail_messages;
CREATE TRIGGER mail_mentions_task BEFORE INSERT ON mail_mentions
 WHEN NEW.task_id IS NOT (SELECT task_id FROM mail_messages WHERE id=NEW.message_id)
 BEGIN SELECT RAISE(ABORT,'FOREIGN KEY constraint failed'); END;
CREATE TRIGGER mail_mentions_task_change BEFORE UPDATE OF message_id,task_id ON mail_mentions
 WHEN NEW.task_id IS NOT (SELECT task_id FROM mail_messages WHERE id=NEW.message_id)
 BEGIN SELECT RAISE(ABORT,'FOREIGN KEY constraint failed'); END;
`

const migration10 = `
CREATE TABLE task_claims(
 task_id TEXT NOT NULL REFERENCES tasks(id), path TEXT NOT NULL,
 claimed_by TEXT NOT NULL REFERENCES agents(id), claimed_at TEXT NOT NULL,
 PRIMARY KEY(task_id,path)
) WITHOUT ROWID;
CREATE INDEX operation_receipts_age ON operation_receipts(received_at,actor,operation_id);
CREATE TABLE expired_operations(
 actor TEXT NOT NULL, operation_id TEXT NOT NULL, outcome TEXT NOT NULL,
 PRIMARY KEY(actor,operation_id)
) WITHOUT ROWID;
`

const migration11 = `
ALTER TABLE lifecycle_history ADD COLUMN actor_login TEXT;
ALTER TABLE lifecycle_history ADD COLUMN actor_name TEXT;
ALTER TABLE task_history ADD COLUMN actor_login TEXT;
ALTER TABLE task_history ADD COLUMN actor_name TEXT;
ALTER TABLE task_questions ADD COLUMN actor_login TEXT;
ALTER TABLE task_questions ADD COLUMN actor_name TEXT;
ALTER TABLE mail_messages ADD COLUMN actor_login TEXT;
ALTER TABLE mail_messages ADD COLUMN actor_name TEXT;
ALTER TABLE operation_receipts ADD COLUMN actor_login TEXT;
ALTER TABLE operation_receipts ADD COLUMN actor_name TEXT;
`

// migrations holds the script that moves the schema from version v-1 to v at
// index v; migrate makes version 1 itself.
var migrations = [schemaVersion + 1]string{2: migration2, 3: migration3, 4: migration4, 5: migration5, 6: migration6, 7: migration7, 8: migration8, 9: migration9, 10: migration10, 11: migration11, 12: migration12, 13: migration13, 14: migration14, 15: migration15, 16: migration16, 17: migration17}

// afterMigration holds the Go step that runs after the script of a version.
var afterMigration = map[int]func(context.Context, *sql.Tx) error{16: rebuildRuntimeClaims}

// migrate runs every migration the database lacks in one transaction.
// Schema 8 rebuilds tables that other tables reference, which SQLite allows
// only with foreign keys off, and it cannot change that inside a transaction.
// So the migrations run on one connection with foreign keys off, and
// PRAGMA foreign_key_check must find no broken reference before the commit.
func (s *Store) migrate(ctx context.Context, migration string) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return storageError(err)
	}
	defer conn.Close()

	if _, err = conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
		return storageError(err)
	}

	defer conn.ExecContext(context.Background(), "PRAGMA foreign_keys=ON")

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return storageError(err)
	}
	defer tx.Rollback()

	var version, app int
	if err = errors.Join(tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version), tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&app)); err != nil {
		return storageError(err)
	}

	if version == schemaVersion && app == applicationID {
		return nil
	}

	if version > schemaVersion && app == applicationID {
		return unusableDatabase("the state database %s has schema version %d, but this a-stack supports schema version %d or older; update a-stack with a-stack update, or restore a backup made with this version: %s", s.path, version, schemaVersion, restoreDocs)
	}

	if version > schemaVersion || version < 0 || (version > 0 && app != applicationID) || (version == 0 && app != 0) {
		return unusableDatabase("the state database %s is not an a-stack database or has an unknown schema (version %d); use another state directory, or restore a backup: %s", s.path, version, restoreDocs)
	}

	if version == 0 {
		var count int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*'").Scan(&count); err != nil {
			return storageError(err)
		}

		if count != 0 {
			return unusableDatabase("the state database %s is not an a-stack database or has an unknown schema (version 0); use another state directory, or restore a backup: %s", s.path, restoreDocs)
		}

		if _, err = tx.ExecContext(ctx, migration); err != nil {
			return storageError(err)
		}

		if _, err = tx.ExecContext(ctx, "INSERT INTO metadata(key,value) VALUES('database_id',?)", opaqueID()); err != nil {
			return storageError(err)
		}

		if _, err = tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=1; PRAGMA application_id=%d", applicationID)); err != nil {
			return storageError(err)
		}

		version = 1
	}

	for v := version + 1; v <= schemaVersion; v++ {
		_, err = tx.ExecContext(ctx, migrations[v]+"\n;PRAGMA user_version="+strconv.Itoa(v))
		if after := afterMigration[v]; err == nil && after != nil {
			err = after(ctx, tx)
		}

		if err != nil {
			return storageError(err)
		}
	}

	var broken bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_check)").Scan(&broken); err != nil {
		return storageError(err)
	}

	if broken {
		return unusableDatabase("the state database %s has broken references (PRAGMA foreign_key_check), so it was not migrated; restore a backup: %s", s.path, restoreDocs)
	}

	if err = tx.Commit(); err != nil {
		return storageError(err)
	}

	return nil
}
