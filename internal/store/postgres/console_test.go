package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vanducng/miu-cr/internal/store"
)

func openConsole(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("MIUCR_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("MIUCR_TEST_PG_DSN not set")
	}
	s, err := Open(context.Background(), dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.db.ExecContext(context.Background(), `TRUNCATE console_audit, console_sessions, console_users RESTART IDENTITY`); err != nil {
		t.Fatalf("truncate console tables: %v", err)
	}
	return s
}

func consoleSession(token string, now time.Time) store.ConsoleSession {
	h := sha256.Sum256([]byte(token))
	return store.ConsoleSession{TokenHash: h[:], Subject: "gh:424242", Login: "octo", Role: "admin", Method: "github", CSRF: strings.Repeat("c", 43), CreatedAt: now, ExpiresAt: now.Add(8 * time.Hour)}
}

func TestConsoleUsersStartEmpty(t *testing.T) {
	s := openConsole(t)
	ctx := context.Background()
	if _, ok, err := s.ConsoleUser(ctx, 424242); err != nil || ok {
		t.Fatalf("built-in user = %v %v", ok, err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO console_users (github_id, role, source) VALUES (424242, 'admin', 'added')`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := s.RecordConsoleSignIn(ctx, 424242, "octo", now); err != nil {
		t.Fatal(err)
	}
	u, ok, err := s.ConsoleUser(ctx, 424242)
	if err != nil || !ok || u.Login != "octo" || u.Role != "admin" || !u.LastSignInAt.Equal(now) {
		t.Fatalf("sign-in = %+v %v %v", u, ok, err)
	}
}

func TestConsoleSessionsAreFoundByHashUntilRevokedOrExpired(t *testing.T) {
	s := openConsole(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	cs := consoleSession("tok-1", now)
	if err := s.CreateConsoleSession(ctx, cs); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.ConsoleSessionByHash(ctx, cs.TokenHash, now.Add(time.Hour))
	if err != nil || !ok || got.Subject != "gh:424242" || got.CSRF != cs.CSRF {
		t.Fatalf("lookup = %+v %v %v", got, ok, err)
	}
	if _, ok, _ := s.ConsoleSessionByHash(ctx, cs.TokenHash, now.Add(9*time.Hour)); ok {
		t.Fatal("an expired session was found")
	}
	if err := s.RevokeConsoleSession(ctx, cs.TokenHash, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.ConsoleSessionByHash(ctx, cs.TokenHash, now.Add(time.Hour)); ok {
		t.Fatal("a revoked session was found")
	}
	var stored []byte
	if err := s.db.QueryRowContext(ctx, `SELECT token_hash FROM console_sessions`).Scan(&stored); err != nil || bytes.Contains(stored, []byte("tok-1")) {
		t.Fatalf("the token itself was stored: %v", err)
	}
}

func TestConsoleTablesRefuseBadRows(t *testing.T) {
	s := openConsole(t)
	ctx := context.Background()
	now := time.Now().UTC()
	bad := map[string]store.ConsoleSession{
		"short hash": func() store.ConsoleSession { c := consoleSession("a", now); c.TokenHash = []byte("x"); return c }(),
		"subject":    func() store.ConsoleSession { c := consoleSession("b", now); c.Subject = "octo"; return c }(),
		"role":       func() store.ConsoleSession { c := consoleSession("c", now); c.Role = "root"; return c }(),
		"method":     func() store.ConsoleSession { c := consoleSession("d", now); c.Method = "saml"; return c }(),
		"past expiry": func() store.ConsoleSession {
			c := consoleSession("e", now)
			c.ExpiresAt = now.Add(-time.Minute)
			return c
		}(),
		"short csrf": func() store.ConsoleSession { c := consoleSession("f", now); c.CSRF = "x"; return c }(),
	}
	for name, cs := range bad {
		if err := s.CreateConsoleSession(ctx, cs); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, e := range map[string]store.ConsoleAuditEntry{
		"actor":  {Actor: "root", Action: "console.sign_in", Result: "done", CreatedAt: now},
		"action": {Actor: "anonymous", Action: "Sign In", Result: "done", CreatedAt: now},
		"result": {Actor: "anonymous", Action: "console.sign_in", Result: "", CreatedAt: now},
		"method": {Actor: "anonymous", Action: "console.sign_in", Method: "saml", Result: "done", CreatedAt: now},
		"detail": {Actor: "anonymous", Action: "console.sign_in", Result: "done", Detail: strings.Repeat("x", 501), CreatedAt: now},
	} {
		if err := s.AppendConsoleAudit(ctx, e); err == nil {
			t.Errorf("audit %s: accepted", name)
		}
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO console_users (github_id, role, source) VALUES (0, 'admin', 'added')`); err == nil {
		t.Error("user id 0 accepted")
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO console_users (github_id, role, source) VALUES (5, 'owner', 'added')`); err == nil {
		t.Error("an unknown role accepted")
	}
}

func TestConsoleAuditListsNewestFirstAndPrunes(t *testing.T) {
	s := openConsole(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	for i, action := range []string{"console.sign_in", "model.sign_in", "console.sign_out"} {
		if err := s.AppendConsoleAudit(ctx, store.ConsoleAuditEntry{Actor: "gh:424242", Login: "octo", Action: action, Method: "github", Result: "done", CreatedAt: now.Add(time.Duration(i) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AppendConsoleAudit(ctx, store.ConsoleAuditEntry{Actor: "anonymous", Action: "console.sign_in", Result: "refused", CreatedAt: now.AddDate(-2, 0, 0)}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListConsoleAudit(ctx, 2)
	if err != nil || len(got) != 2 || got[0].Action != "console.sign_out" || got[1].Action != "model.sign_in" {
		t.Fatalf("list = %+v %v", got, err)
	}
	old := consoleSession("old", now.Add(-48*time.Hour))
	live := consoleSession("live", now)
	for _, cs := range []store.ConsoleSession{old, live} {
		if err := s.CreateConsoleSession(ctx, cs); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PruneConsole(ctx, now.AddDate(0, 0, -400), now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var audits, sessions int
	_ = s.db.QueryRowContext(ctx, `SELECT count(*) FROM console_audit`).Scan(&audits)
	_ = s.db.QueryRowContext(ctx, `SELECT count(*) FROM console_sessions`).Scan(&sessions)
	if audits != 3 || sessions != 1 {
		t.Fatalf("after prune: %d audits, %d sessions; want 3 and 1", audits, sessions)
	}
}

func TestConsoleMigrationIsReversible(t *testing.T) {
	s := openConsole(t)
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, consoleDownSQL); err != nil {
		t.Fatal(err)
	}
	var tables int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_name LIKE 'console_%'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("tables left: %d %v", tables, err)
	}
	if _, err := tx.ExecContext(ctx, consoleSchemaSQL); err != nil {
		t.Fatalf("migration 0016 is not re-runnable after its rollback: %v", err)
	}
}

func TestConsoleStoreBoundaries(t *testing.T) {
	s := openConsole(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	cs := consoleSession("edge", now)
	if err := s.CreateConsoleSession(ctx, cs); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.ConsoleSessionByHash(ctx, cs.TokenHash, cs.ExpiresAt); ok {
		t.Fatal("a session was found at its expiry instant")
	}
	if _, ok, _ := s.ConsoleSessionByHash(ctx, cs.TokenHash, cs.ExpiresAt.Add(-time.Microsecond)); !ok {
		t.Fatal("a session was lost just before its expiry")
	}
	first := now.Add(time.Minute)
	if err := s.RevokeConsoleSession(ctx, cs.TokenHash, first); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeConsoleSession(ctx, cs.TokenHash, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var revoked time.Time
	if err := s.db.QueryRowContext(ctx, `SELECT revoked_at FROM console_sessions`).Scan(&revoked); err != nil || !revoked.Equal(first) {
		t.Fatalf("a second revoke moved revoked_at to %v: %v", revoked, err)
	}
	for _, action := range []string{"console.sign_in", "console.sign_out"} {
		if err := s.AppendConsoleAudit(ctx, store.ConsoleAuditEntry{Actor: "gh:424242", Login: "octo", Action: action, Method: "github", Result: "done", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ListConsoleAudit(ctx, 2)
	if err != nil || len(got) != 2 || got[0].Action != "console.sign_out" {
		t.Fatalf("rows with one timestamp are not newest-written first: %+v %v", got, err)
	}
	if err := s.PruneConsole(ctx, now, now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var audits int
	_ = s.db.QueryRowContext(ctx, `SELECT count(*) FROM console_audit`).Scan(&audits)
	if audits != 2 {
		t.Fatalf("prune removed rows written at its cutoff: %d left", audits)
	}
}
