package postgres

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vanducng/miu-cr/internal/cli/clierr"
	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/store"
)

// Migration 0009 adds the console's provider accounts and the provider limits.
//
// provider_accounts: one row per key added in the console; sealed is the key
// under AES-256-GCM, bound to the row id. Query: full list in creation order.
//
// provider_limits: one row per limited provider, "account:<id>" or
// "config:<name>". Rows are overwritten or cleared, so the table stays small.
const providerAccountsSchemaSQL = `
CREATE TABLE IF NOT EXISTS provider_accounts (
 id BIGSERIAL PRIMARY KEY,
 name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
 kind TEXT NOT NULL CHECK (kind IN ('anthropic','openai')),
 base_url TEXT NOT NULL CHECK (length(base_url) BETWEEN 1 AND 500),
 model TEXT NOT NULL CHECK (length(model) BETWEEN 1 AND 200),
 auth TEXT NOT NULL CHECK (auth IN ('api_key','bearer')),
 key_hint TEXT NOT NULL CHECK (length(key_hint) <= 8),
 sealed BYTEA NOT NULL,
 enabled BOOLEAN NOT NULL DEFAULT true,
 preferred BOOLEAN NOT NULL DEFAULT false,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 CHECK (kind = 'anthropic' OR auth = 'api_key')
);
CREATE UNIQUE INDEX IF NOT EXISTS provider_accounts_name_idx ON provider_accounts (lower(name));
CREATE TABLE IF NOT EXISTS provider_limits (
 provider TEXT PRIMARY KEY CHECK (provider ~ '^(account|config):.+$'),
 limited_until TIMESTAMPTZ NOT NULL,
 reason TEXT NOT NULL DEFAULT '' CHECK (length(reason) <= 40),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
`

const providerSealVersion byte = 1

// ProviderAccountStore seals provider keys with a key derived from MIUCR_OAUTH_KEY.
type ProviderAccountStore struct {
	db   *sql.DB
	aead cipher.AEAD
}

var (
	_ store.ProviderAccountStore = (*ProviderAccountStore)(nil)
	_ store.ProviderLimitStore   = (*Store)(nil)
)

func (s *Store) ProviderAccountStore(key []byte) (store.ProviderAccountStore, error) {
	if len(key) != config.OAuthKeySize {
		return nil, config.OAuthKeyError("oauth.key_invalid", fmt.Sprintf("%s must decode to %d bytes, got %d", config.OAuthKeyEnv, config.OAuthKeySize, len(key)))
	}
	sealKey, err := hkdf.Key(sha256.New, key, nil, "miucr provider account seal v1", 32)
	if err != nil {
		return nil, fmt.Errorf("derive provider seal key: %w", err)
	}
	block, err := aes.NewCipher(sealKey)
	if err != nil {
		return nil, fmt.Errorf("init provider cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init provider cipher: %w", err)
	}
	return &ProviderAccountStore{db: s.db, aead: aead}, nil
}

func providerSealAAD(id int64) []byte { return fmt.Appendf(nil, "miucr provider_accounts %d", id) }

func (p *ProviderAccountStore) seal(id int64, key string) ([]byte, error) {
	nonce := make([]byte, p.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("provider seal nonce: %w", err)
	}
	out := append([]byte{providerSealVersion}, nonce...)
	return p.aead.Seal(out, nonce, []byte(key), providerSealAAD(id)), nil
}

func (p *ProviderAccountStore) ListProviderAccounts(ctx context.Context) ([]store.ProviderAccount, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT id, name, kind, base_url, model, auth, key_hint, enabled, preferred, created_at, updated_at FROM provider_accounts ORDER BY id`)
	if err != nil {
		return nil, unavailable("list provider accounts", err)
	}
	defer rows.Close()
	var out []store.ProviderAccount
	for rows.Next() {
		var a store.ProviderAccount
		if err := rows.Scan(&a.ID, &a.Name, &a.Kind, &a.BaseURL, &a.Model, &a.Auth, &a.KeyHint, &a.Enabled, &a.Preferred, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, unavailable("list provider accounts", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable("list provider accounts", err)
	}
	return out, nil
}

func (p *ProviderAccountStore) CreateProviderAccount(ctx context.Context, a store.ProviderAccount, key string) (store.ProviderAccount, error) {
	if err := p.db.QueryRowContext(ctx, `SELECT nextval(pg_get_serial_sequence('provider_accounts','id'))`).Scan(&a.ID); err != nil {
		return store.ProviderAccount{}, unavailable("create provider account", err)
	}
	sealed, err := p.seal(a.ID, key)
	if err != nil {
		return store.ProviderAccount{}, err
	}
	a.KeyHint = keyHint(key)
	err = p.db.QueryRowContext(ctx, `INSERT INTO provider_accounts (id, name, kind, base_url, model, auth, key_hint, sealed, enabled, preferred)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING created_at, updated_at`,
		a.ID, a.Name, a.Kind, a.BaseURL, a.Model, a.Auth, a.KeyHint, sealed, a.Enabled, a.Preferred).Scan(&a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return store.ProviderAccount{}, providerWriteErr("create provider account", err)
	}
	return a, nil
}

func (p *ProviderAccountStore) UpdateProviderAccount(ctx context.Context, a store.ProviderAccount, key string) (bool, error) {
	var sealed []byte
	hint := ""
	if key != "" {
		var err error
		if sealed, err = p.seal(a.ID, key); err != nil {
			return false, err
		}
		hint = keyHint(key)
	}
	n, err := execRows(ctx, p.db, `UPDATE provider_accounts SET name=$2, kind=$3, base_url=$4, model=$5, auth=$6, enabled=$7, preferred=$8,
 key_hint=CASE WHEN $9::bytea IS NULL THEN key_hint ELSE $10 END, sealed=COALESCE($9::bytea, sealed), updated_at=now() WHERE id=$1`,
		a.ID, a.Name, a.Kind, a.BaseURL, a.Model, a.Auth, a.Enabled, a.Preferred, sealed, hint)
	if err != nil {
		return false, providerWriteErr("update provider account", err)
	}
	return n > 0, nil
}

func (p *ProviderAccountStore) DeleteProviderAccount(ctx context.Context, id int64) (bool, error) {
	n, err := execRows(ctx, p.db, `DELETE FROM provider_accounts WHERE id=$1`, id)
	if err != nil {
		return false, unavailable("delete provider account", err)
	}
	return n > 0, nil
}

func (p *ProviderAccountStore) ProviderAccountKey(ctx context.Context, id int64) (string, error) {
	var sealed []byte
	if err := p.db.QueryRowContext(ctx, `SELECT sealed FROM provider_accounts WHERE id=$1`, id).Scan(&sealed); err != nil {
		return "", unavailable("read provider account key", err)
	}
	n := p.aead.NonceSize()
	if len(sealed) >= 1+n && sealed[0] == providerSealVersion {
		if plain, err := p.aead.Open(nil, sealed[1:1+n], sealed[1+n:], providerSealAAD(id)); err == nil {
			return string(plain), nil
		}
	}
	return "", &clierr.CLIError{
		Code:    "provider.decrypt_failed",
		Message: "the stored provider key could not be decrypted with " + config.OAuthKeyEnv,
		Hint:    "enter the API key again in the console, or restore the previous " + config.OAuthKeyEnv,
		Exit:    2,
	}
}

func (s *Store) ProviderLimits(ctx context.Context) (map[string]store.ProviderLimit, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT provider, limited_until, reason FROM provider_limits`)
	if err != nil {
		return nil, unavailable("read provider limits", err)
	}
	defer rows.Close()
	out := map[string]store.ProviderLimit{}
	for rows.Next() {
		var name string
		var l store.ProviderLimit
		if err := rows.Scan(&name, &l.Until, &l.Reason); err != nil {
			return nil, unavailable("read provider limits", err)
		}
		out[name] = l
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable("read provider limits", err)
	}
	return out, nil
}

func (s *Store) SetProviderLimit(ctx context.Context, provider string, l store.ProviderLimit) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO provider_limits (provider, limited_until, reason, updated_at) VALUES ($1,$2,$3,$4)
ON CONFLICT (provider) DO UPDATE SET limited_until=EXCLUDED.limited_until, reason=EXCLUDED.reason, updated_at=EXCLUDED.updated_at`, provider, l.Until, l.Reason, time.Now().UTC())
	if err != nil {
		return unavailable("save provider limit", err)
	}
	return nil
}

func (s *Store) ClearProviderLimit(ctx context.Context, provider string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM provider_limits WHERE provider=$1`, provider); err != nil {
		return unavailable("clear provider limit", err)
	}
	return nil
}

// keyHint is the key's last four characters; a short key gives none away.
func keyHint(key string) string {
	if len(key) < 16 {
		return ""
	}
	return key[len(key)-4:]
}

func providerWriteErr(op string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return store.ErrProviderAccountName
	}
	return unavailable(op, err)
}
