package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/vanducng/miu-cr/internal/store"
)

var _ store.ConsoleStore = (*Store)(nil)

func (s *Store) ConsoleUser(ctx context.Context, githubID int64) (store.ConsoleUser, bool, error) {
	var u store.ConsoleUser
	var last sql.NullTime
	err := s.db.QueryRowContext(ctx, `SELECT github_id, login, role, source, last_sign_in_at FROM console_users WHERE github_id=$1`, githubID).
		Scan(&u.GithubID, &u.Login, &u.Role, &u.Source, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ConsoleUser{}, false, nil
	}
	if err != nil {
		return store.ConsoleUser{}, false, unavailable("read console user", err)
	}
	u.LastSignInAt = last.Time
	return u, true, nil
}

func (s *Store) RecordConsoleSignIn(ctx context.Context, githubID int64, login string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE console_users SET login=$2, last_sign_in_at=$3, updated_at=$3 WHERE github_id=$1`, githubID, login, at)
	if err != nil {
		return unavailable("record console sign-in", err)
	}
	return nil
}

func (s *Store) CreateConsoleSession(ctx context.Context, cs store.ConsoleSession) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO console_sessions (token_hash, subject, login, role, method, csrf, expires_at, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$8)`, cs.TokenHash, cs.Subject, cs.Login, cs.Role, cs.Method, cs.CSRF, cs.ExpiresAt, cs.CreatedAt)
	if err != nil {
		return unavailable("create console session", err)
	}
	return nil
}

func (s *Store) ConsoleSessionByHash(ctx context.Context, tokenHash []byte, now time.Time) (store.ConsoleSession, bool, error) {
	var cs store.ConsoleSession
	err := s.db.QueryRowContext(ctx, `SELECT token_hash, subject, login, role, method, csrf, created_at, expires_at FROM console_sessions
WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at > $2`, tokenHash, now).
		Scan(&cs.TokenHash, &cs.Subject, &cs.Login, &cs.Role, &cs.Method, &cs.CSRF, &cs.CreatedAt, &cs.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ConsoleSession{}, false, nil
	}
	if err != nil {
		return store.ConsoleSession{}, false, unavailable("read console session", err)
	}
	return cs, true, nil
}

func (s *Store) RevokeConsoleSession(ctx context.Context, tokenHash []byte, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE console_sessions SET revoked_at=$2, updated_at=$2 WHERE token_hash=$1 AND revoked_at IS NULL`, tokenHash, at)
	if err != nil {
		return unavailable("revoke console session", err)
	}
	return nil
}

func (s *Store) AppendConsoleAudit(ctx context.Context, e store.ConsoleAuditEntry) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO console_audit (actor, login, action, method, result, detail, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		e.Actor, e.Login, e.Action, e.Method, e.Result, e.Detail, e.CreatedAt)
	if err != nil {
		return unavailable("append console audit", err)
	}
	return nil
}

func (s *Store) ListConsoleAudit(ctx context.Context, limit int) ([]store.ConsoleAuditEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, actor, login, action, method, result, detail, created_at FROM console_audit ORDER BY created_at DESC, id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, unavailable("list console audit", err)
	}
	defer rows.Close()
	var out []store.ConsoleAuditEntry
	for rows.Next() {
		var e store.ConsoleAuditEntry
		if err := rows.Scan(&e.ID, &e.Actor, &e.Login, &e.Action, &e.Method, &e.Result, &e.Detail, &e.CreatedAt); err != nil {
			return nil, unavailable("list console audit", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable("list console audit", err)
	}
	return out, nil
}

func (s *Store) PruneConsole(ctx context.Context, auditBefore, sessionsBefore time.Time) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM console_audit WHERE created_at < $1`, auditBefore); err != nil {
		return unavailable("prune console audit", err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM console_sessions WHERE expires_at < $1`, sessionsBefore); err != nil {
		return unavailable("prune console sessions", err)
	}
	return nil
}
