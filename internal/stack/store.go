package stack

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Store struct {
	db                *sql.DB
	path              string
	id                string
	sqliteVersion     string
	noticeWake        func()
	budget            writeBudget
	disk              diskSpace
	marksMu           sync.Mutex
	marks             map[string]archiveMarkState // by Session ID
	nextReceiptExpiry atomic.Int64                // next scheduled pass, Unix seconds
	// Migrated is one line for stderr after a schema migration, else empty.
	Migrated string
}

// stmtCacheSize bounds the prepared statements the driver keeps. Past it, the
// driver finalizes the least recently used one. Multi-statement scripts, such
// as the migrations, are never cached.
const stmtCacheSize = 128

// JournalSizeLimit is the size that SQLite cuts the WAL file back to when it
// starts the WAL again after a checkpoint. A burst, such as a migration or a
// mail flood, can grow the WAL far past the about 4 MB that the default
// automatic checkpoint (every 1,000 pages) leaves; without a limit the file
// keeps that size until the service stops. Twice the normal size means that
// ordinary use never cuts and grows the file again.
const JournalSizeLimit = 8 << 20

// driverName is go-sqlite3 with JournalSizeLimit set on each new connection;
// the driver has no DSN parameter for it. sqlite_cgo.go registers it.
const driverName = "sqlite3-a-stack"

// fileURI is the SQLite URI of a database file.
func fileURI(path string) string { return sqliteURI(path, runtime.GOOS == "windows") }

// sqliteURI writes a Windows path as file:///C:/folder/state.db: SQLite
// refuses a URI with any host but an empty one or localhost, and the
// backslashes of C:\folder would become part of a host.
func sqliteURI(path string, windows bool) string {
	if windows {
		path = "/" + strings.ReplaceAll(path, `\`, "/")
	}

	return (&url.URL{Scheme: "file", Path: path}).String()
}

func openStore(ctx context.Context, path string) (*Store, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, storageError(err)
	}

	if info.Size() == 0 {
		// Operator credentials are written only after the schema commit.
		_, err = os.Lstat(filepath.Join(filepath.Dir(path), "operator.json"))
		if err == nil {
			return nil, unusableDatabase("the state database %s is empty in an initialized state directory; keep the files and restore a backup: %s", path, restoreDocs)
		}

		if !os.IsNotExist(err) {
			return nil, storageError(err)
		}
	}

	// The driver keeps up to stmtCacheSize single-statement queries prepared on
	// the one connection, so hot queries are not compiled again on every call.
	db, err := sql.Open(driverName, fileURI(path)+"?_journal_mode=WAL&_synchronous=FULL&_foreign_keys=on&_busy_timeout=5000&_txlock=immediate&_stmt_cache_size="+strconv.Itoa(stmtCacheSize))
	if err != nil {
		return nil, storageError(err)
	}

	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &Store{db: db, path: path}
	ok := false
	defer func() {
		if !ok {
			db.Close()
		}
	}()

	if err = db.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&s.sqliteVersion); err != nil {
		return nil, databaseStartError(path, err)
	}

	if !sqliteSupported(s.sqliteVersion) {
		return nil, failure("storage_unavailable", "SQLite >=3.51.3 is required")
	}

	// A damaged database must stop the start here, before it says ready.
	var check string
	if err = db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&check); err != nil {
		return nil, databaseStartError(path, err)
	}

	if check != "ok" {
		return nil, unusableDatabase("the state database %s failed the integrity check (PRAGMA quick_check); stop here, keep the file, and restore a backup: %s", path, restoreDocs)
	}

	var version, app int
	if err = errors.Join(db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version), db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&app)); err != nil {
		return nil, storageError(err)
	}

	backup := ""
	if version > 0 && version < schemaVersion && app == applicationID {
		if backup, err = s.backupBeforeMigration(ctx, version); err != nil {
			return nil, err
		}
	}

	started := time.Now()

	if err = s.migrate(ctx, migration1); err != nil {
		return nil, err
	}

	if backup != "" {
		s.Migrated = fmt.Sprintf("Migrated the state database from schema %d to %d in %.1f s. The copy from before is %s; an older a-stack cannot open the database now. To go back: %s", version, schemaVersion, time.Since(started).Seconds(), backup, goBackDocs)
	}

	// Close the connection that ran the migrations, and with it every statement
	// it cached against the old schema. The pool opens a fresh one on demand.
	db.SetMaxIdleConns(0)
	db.SetMaxIdleConns(1)

	if err = s.recoverNotices(ctx); err != nil {
		return nil, err
	}

	if err = s.recoverRelayStartup(ctx); err != nil {
		return nil, err
	}

	if err = db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='database_id'").Scan(&s.id); err != nil || !validToken(s.id) {
		return nil, storageError(err)
	}

	ok = true

	return s, nil
}

const (
	restoreDocs = "https://github.com/mzmzeee/a-stack/blob/main/docs/foundation.md#backup-and-restore"
	goBackDocs  = "https://github.com/mzmzeee/a-stack/blob/main/docs/install.md#go-back-to-an-older-version"
)

type CapabilityKind string

const (
	OperatorCapability CapabilityKind = "operator"
	AgentCapability    CapabilityKind = "agent"
	BrowserCapability  CapabilityKind = "browser"
)

func validKind(k CapabilityKind) bool {
	return k == OperatorCapability || k == AgentCapability || k == BrowserCapability
}

type Principal struct {
	Kind      CapabilityKind
	SubjectID string
	SessionID string
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// issueViewToken stores the hash of a new view token for one Session in the
// caller's transaction and returns the token. Operator and Agent credentials
// are not issued here: the CLI makes them and the service stores their hash.
func issueViewToken(ctx context.Context, tx *sql.Tx, session string) (string, error) {
	token := opaqueID()

	_, err := tx.ExecContext(ctx, "INSERT INTO capabilities(token_hash,kind,subject_id,session_id,expires_at) VALUES(?,'browser',?,?,?)", tokenHash(token), opaqueID(), session, clockNow().Add(ViewTokenAge).Unix())
	if err != nil {
		return "", storageError(err)
	}

	return token, nil
}

func authenticate(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, token string,
) (Principal, error) {
	var p Principal
	if !validToken(token) {
		return p, failure("unauthorized", "valid bearer credential required")
	}

	// An Operator credential is service-wide only when it is marked as an
	// owner's; one without that mark and without its Session has no access.
	var (
		expires  int64
		unscoped bool
	)

	err := q.QueryRowContext(ctx, "SELECT c.kind,c.subject_id,coalesce(o.session_id,c.session_id),c.expires_at,c.kind='operator' AND c.owner=0 AND o.session_id IS NULL FROM capabilities c LEFT JOIN session_operators o ON o.token_hash=c.token_hash WHERE c.token_hash=?", tokenHash(token)).Scan(&p.Kind, &p.SubjectID, &p.SessionID, &expires, &unscoped)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (unscoped || expires != 0 && expires <= clockNow().Unix()) {
		return p, failure("unauthorized", "valid bearer credential required")
	}

	if err != nil {
		return p, storageError(err)
	}

	return p, nil
}

func (s *Store) ensureOperator(ctx context.Context, dir string) error {
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM capabilities WHERE kind='operator' AND owner=1").Scan(&count); err != nil {
		return storageError(err)
	}

	path := filepath.Join(dir, "operator.json")
	_, statErr := os.Lstat(path)
	if count == 0 && os.IsNotExist(statErr) {
		if err := writePrivate(path, Credential{Kind: OperatorCapability, Token: opaqueID()}, false); err != nil {
			return err
		}
	}

	c, err := ReadCredential(path)
	if err != nil {
		return failure("storage_unavailable", "Operator credential missing or unsafe; restore the original private credential file")
	}

	if c.Kind != OperatorCapability {
		return failure("storage_unavailable", "invalid Operator credential")
	}

	if count == 0 {
		// File-first bootstrap is restartable after a crash; never rotate an
		// established credential merely because a local file disappeared.
		_, err = s.db.ExecContext(ctx, "INSERT INTO capabilities(token_hash,kind,subject_id,session_id,owner) VALUES(?,'operator',?,'',1)", tokenHash(c.Token), opaqueID())
		if err != nil {
			return storageError(err)
		}
	}

	p, err := authenticate(ctx, s.db, c.Token)
	if err != nil || p.Kind != OperatorCapability {
		return failure("storage_unavailable", "Operator credential does not match this database")
	}

	return nil
}

type Operation struct {
	ID      string
	Name    string
	Scope   string
	Payload json.RawMessage
}

// Receipt contains references and scalar outcomes only; never put a body or
// snapshot in Outcome, ResourceID or BodyRef. Later slices persist bodies once.
type Receipt struct {
	ActorLogin  string `json:"actor_login,omitempty"`
	ActorName   string `json:"actor_name,omitempty"`
	OperationID string `json:"operation_id"`
	ResourceID  string `json:"resource_id"`
	Revision    int64  `json:"revision"`
	Outcome     string `json:"outcome"`
	BodyRef     string `json:"body_ref,omitempty"`
	ReceivedAt  string `json:"received_at"`
}

// Mutate reauthenticates inside the serialized transaction. Replay authorization
// is mandatory and distinct from write authorization: it must check current read
// access even after closure/removal for a matching digest. Mismatches return only
// operation_conflict after authentication, without invoking typed replay or
// exposing the saved receipt. apply owns current role, openness, reference,
// expected revision checks, mutation and history/mention inserts in this same tx.
// Both callbacks must do database work only, with no network or terminal calls.
func (s *Store) Mutate(ctx context.Context, token string, op Operation,
	authorizeReplay func(context.Context, *sql.Tx, Principal, Receipt) error,
	apply func(context.Context, *sql.Tx, Principal) (Receipt, error),
) (Receipt, error) {
	empty := Receipt{}
	if !validOperationID(op.ID) {
		return empty, failure("invalid_input", OperationIDRule)
	}

	if len(op.Name) == 0 || len(op.Name) > 64 || len(op.Scope) == 0 || len(op.Scope) > 128 || len(op.Payload) > MaxRequestBytes || !json.Valid(op.Payload) || authorizeReplay == nil || apply == nil {
		return empty, failure("invalid_input", "bounded payload, scope and authorization callbacks required")
	}

	b, _ := json.Marshal(struct {
		Name, Scope string
		Payload     json.RawMessage
	}{op.Name, op.Scope, op.Payload})
	sum := sha256.Sum256(b)
	digest := hex.EncodeToString(sum[:])

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, storageError(err)
	}
	defer tx.Rollback()

	p, err := authenticate(ctx, tx, token)
	if err != nil {
		return empty, err
	}

	// The answer to a Needs you question is the view's one write.
	if p.Kind == BrowserCapability && op.Name != "task.answer" {
		return empty, failure("forbidden", "browser credentials are read-only")
	}

	actor := string(p.Kind) + ":" + p.SubjectID
	var r Receipt

	var oldDigest string
	err = tx.QueryRowContext(ctx, `SELECT digest,operation_id,resource_id,revision,outcome,body_ref,received_at,COALESCE(actor_login,''),COALESCE(actor_name,'') FROM operation_receipts WHERE actor=? AND operation_id=?`, actor, op.ID).Scan(&oldDigest, &r.OperationID, &r.ResourceID, &r.Revision, &r.Outcome, &r.BodyRef, &r.ReceivedAt, &r.ActorLogin, &r.ActorName)
	if err == nil {
		received, parseErr := time.Parse(time.RFC3339Nano, r.ReceivedAt)
		if parseErr != nil {
			return empty, storageError(parseErr)
		}

		if !received.After(clockNow().Add(-ReceiptAge)) {
			return empty, expiredOperation()
		}

		// A different command may use another resource type. A digest mismatch
		// discloses no saved data and must not enter that command's typed replay.
		if oldDigest != digest {
			return empty, failure("operation_conflict", "operation ID already used with a different payload or scope")
		}

		if err = authorizeReplay(ctx, tx, p, r); err != nil {
			return empty, operationError(op.Name, err)
		}

		return r, nil
	}

	if !errors.Is(err, sql.ErrNoRows) {
		return empty, operationError(op.Name, err)
	}

	var expired bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM expired_operations WHERE actor=? AND operation_id=?)", actor, op.ID).Scan(&expired); err != nil {
		return empty, operationError(op.Name, err)
	}

	if expired {
		return empty, expiredOperation()
	}

	// A replay above is never limited: it stores nothing new.
	if p.Kind == AgentCapability {
		if err = s.budget.check(p.SubjectID, len(op.Payload)); err != nil {
			return empty, err
		}
	}

	r, err = apply(ctx, tx, p)
	if err != nil {
		return empty, operationError(op.Name, err)
	}

	if len(r.ResourceID) == 0 || len(r.ResourceID) > 128 || r.Revision < 0 || len(r.Outcome) == 0 || len(r.Outcome) > 64 || len(r.BodyRef) > 128 {
		return empty, failure("invalid_input", "receipt must contain bounded references and a scalar outcome")
	}

	r.OperationID = op.ID

	r.ReceivedAt = now()
	login, name := operatorActor(ctx, p)
	if login != nil {
		r.ActorLogin, r.ActorName = login.(string), name.(string)
	}

	_, err = tx.ExecContext(ctx, `INSERT INTO operation_receipts(actor,operation_id,name,scope,digest,resource_id,revision,outcome,body_ref,received_at,actor_login,actor_name) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, actor, op.ID, op.Name, op.Scope, digest, r.ResourceID, r.Revision, r.Outcome, r.BodyRef, r.ReceivedAt, login, name)
	if err != nil {
		return empty, operationError(op.Name, err)
	}

	if err = tx.Commit(); err != nil {
		return empty, operationError(op.Name, err)
	}

	if p.Kind == AgentCapability {
		s.budget.charge(p.SubjectID, len(op.Payload))
	}

	if s.noticeWake != nil {
		s.noticeWake()
	}

	return r, nil
}

// OperationIDRule is the error message for an operation ID that breaks it.
const OperationIDRule = "operation ID must be 8–128 letters, digits, _ or -"

func validOperationID(id string) bool {
	if len(id) < 8 || len(id) > 128 {
		return false
	}

	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}

	return true
}
