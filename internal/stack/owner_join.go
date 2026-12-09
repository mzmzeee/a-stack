package stack

import (
	"context"
	"database/sql"
	"time"
)

// Trim Z in comparisons so legacy variable-width fractions order before later instants.
const joinTimeFormat = "2006-01-02T15:04:05.000000000Z"

// CreateOwnerCode stores only a hash. The Operator generates and displays the code locally.
func (s *Store) CreateOwnerCode(ctx context.Context, token, hash string) error {
	if !validHash(hash) {
		return failure("invalid_input", "code hash required")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return storageError(err)
	}
	defer tx.Rollback()

	p, err := authenticate(ctx, tx, token)
	if err != nil {
		return err
	}

	if err = operator(p); err != nil {
		return err
	}

	// Owner-only issuance keeps its small rows permanently: retired hashes cannot be revived.
	var retired bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM owner_join_codes WHERE code_hash=? AND (consumed_hash<>'' OR rtrim(expires_at,'Z')<=rtrim(?,'Z')))", hash, clockNow().UTC().Format(joinTimeFormat)).Scan(&retired); err != nil {
		return storageError(err)
	}

	if retired {
		return failure("conflict", "owner code hash has already been used or expired; generate a new code")
	}

	if _, err = tx.ExecContext(ctx, "INSERT INTO owner_join_codes(code_hash,expires_at) VALUES(?,?) ON CONFLICT DO NOTHING", hash, clockNow().UTC().Add(24*time.Hour).Format(joinTimeFormat)); err != nil {
		return storageError(err)
	}

	return storageOrNil(tx.Commit())
}

func (s *Store) JoinOwner(ctx context.Context, r SessionJoinRequest) error {
	actor, ok := ActorFromContext(ctx)
	if !ok || actor.Login == "" || r.Code == "" {
		return failure("forbidden", "trusted Tailscale identity and owner code required")
	}

	if r.SessionID != "" || !validHash(r.CredentialHash) {
		return failure("invalid_input", "owner credential hash required")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return storageError(err)
	}
	defer tx.Rollback()
	var consumed, login string

	err = tx.QueryRowContext(ctx, "SELECT consumed_hash,login FROM owner_join_codes WHERE code_hash=? AND rtrim(expires_at,'Z')>rtrim(?,'Z')", tokenHash(r.Code), clockNow().UTC().Format(joinTimeFormat)).Scan(&consumed, &login)
	if err != nil && err != sql.ErrNoRows {
		return storageError(err)
	}

	if err == sql.ErrNoRows || (consumed != "" && (consumed != r.CredentialHash || login != actor.Login)) {
		return failure("forbidden", "owner code invalid, expired or used")
	}

	if consumed != "" {
		var existing bool

		err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM capabilities WHERE token_hash=? AND kind='operator' AND owner=1)", r.CredentialHash).Scan(&existing)
		if err != nil {
			return storageError(err)
		}

		if !existing {
			return failure("forbidden", "owner credential no longer active")
		}

		return nil
	}

	if _, err = tx.ExecContext(ctx, "INSERT INTO capabilities(token_hash,kind,subject_id,session_id,owner) VALUES(?,'operator',?,'',1)", r.CredentialHash, opaqueID()); err != nil {
		return failure("conflict", "credential hash already exists")
	}

	if _, err = tx.ExecContext(ctx, "UPDATE owner_join_codes SET consumed_hash=?,login=? WHERE code_hash=?", r.CredentialHash, actor.Login, tokenHash(r.Code)); err != nil {
		return storageError(err)
	}

	return storageOrNil(tx.Commit())
}

// migration17 marks the Operator credentials of the service owners. A Session
// Operator's credential stays unmarked, so it cannot act as an owner even if
// its session_operators row is lost.
const migration17 = `
ALTER TABLE capabilities ADD COLUMN owner INTEGER NOT NULL DEFAULT 0 CHECK(owner IN (0,1));
UPDATE capabilities SET owner=1 WHERE kind='operator' AND token_hash NOT IN (SELECT token_hash FROM session_operators);
`
