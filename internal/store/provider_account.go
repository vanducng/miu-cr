package store

import (
	"context"
	"errors"
	"strconv"
	"time"
)

// ErrProviderAccountName is a name another provider account already has.
var ErrProviderAccountName = errors.New("provider account name is taken")

// ProviderAccount is a model provider key added in the console. It never holds
// the key itself, only its last characters.
type ProviderAccount struct {
	ID      int64
	Name    string
	Kind    string
	BaseURL string
	Model   string
	Auth    string
	KeyHint string
	Enabled bool
	// Preferred accounts are used before the config file's provider; the rest only when it is limited.
	Preferred bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// LimitKey names the account in provider limits. A config provider uses "config:<name>".
func (a ProviderAccount) LimitKey() string { return "account:" + strconv.FormatInt(a.ID, 10) }

// ProviderLimit says a provider refused work and when to try it again.
type ProviderLimit struct {
	Until  time.Time
	Reason string
}

// ProviderAccountStore holds the console's provider accounts with their keys sealed.
type ProviderAccountStore interface {
	ListProviderAccounts(ctx context.Context) ([]ProviderAccount, error)
	CreateProviderAccount(ctx context.Context, a ProviderAccount, key string) (ProviderAccount, error)
	// UpdateProviderAccount keeps the stored key when key is empty. ok is false when the account is gone.
	UpdateProviderAccount(ctx context.Context, a ProviderAccount, key string) (ok bool, err error)
	DeleteProviderAccount(ctx context.Context, id int64) (bool, error)
	ProviderAccountKey(ctx context.Context, id int64) (string, error)
}

// ProviderLimitStore remembers which providers are limited across restarts.
type ProviderLimitStore interface {
	ProviderLimits(ctx context.Context) (map[string]ProviderLimit, error)
	SetProviderLimit(ctx context.Context, provider string, l ProviderLimit) error
	ClearProviderLimit(ctx context.Context, provider string) error
}
