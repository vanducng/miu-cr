package store

import (
	"context"
	"time"
)

// ConsoleUser is a person given a console role by GitHub user id.
type ConsoleUser struct {
	GithubID     int64
	Login        string
	Role         string
	Source       string
	LastSignInAt time.Time
}

// ConsoleSession is a signed-in console session. The token is never stored;
// only its SHA-256 is.
type ConsoleSession struct {
	TokenHash []byte
	Subject   string
	Login     string
	Role      string
	Method    string
	CSRF      string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// ConsoleAuditEntry is one admin action: who, what, when and the result.
type ConsoleAuditEntry struct {
	ID        int64
	Actor     string
	Login     string
	Action    string
	Method    string
	Result    string
	Detail    string
	CreatedAt time.Time
}

// ConsoleStore holds the console's users, sessions and audit log.
type ConsoleStore interface {
	ConsoleUser(ctx context.Context, githubID int64) (ConsoleUser, bool, error)
	RecordConsoleSignIn(ctx context.Context, githubID int64, login string, at time.Time) error
	CreateConsoleSession(ctx context.Context, s ConsoleSession) error
	ConsoleSessionByHash(ctx context.Context, tokenHash []byte, now time.Time) (ConsoleSession, bool, error)
	RevokeConsoleSession(ctx context.Context, tokenHash []byte, at time.Time) error
	AppendConsoleAudit(ctx context.Context, e ConsoleAuditEntry) error
	ListConsoleAudit(ctx context.Context, limit int) ([]ConsoleAuditEntry, error)
	PruneConsole(ctx context.Context, auditBefore, sessionsBefore time.Time) error
}
