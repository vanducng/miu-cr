package postgres

// Migration 0008 adds the admin console's tables.
//
// console_users: one row per person given a role, keyed by the GitHub numeric
// user id so a login rename cannot move a role. The table starts empty; rows
// are added per deployment. Query: point lookup by github_id (primary key).
//
// console_sessions: one row per sign-in. The cookie carries a random token;
// only its SHA-256 is stored, so a database read gives no usable session.
// Sign-out sets revoked_at. Query: point lookup by token_hash (primary key);
// console_sessions_expires_idx serves the prune.
// Retention: deleted one day after expiry.
//
// console_audit: append-only ledger of admin actions. Action and result are
// shaped, not listed, so a new action needs no constraint migration.
// Query: newest first (console_audit_created_idx), which also serves the prune.
// Retention: 400 days.
const consoleSchemaSQL = `
CREATE TABLE IF NOT EXISTS console_users (
 github_id BIGINT PRIMARY KEY CHECK (github_id > 0),
 login TEXT NOT NULL DEFAULT '' CHECK (length(login) <= 39),
 role TEXT NOT NULL CHECK (role IN ('admin','operator','member')),
 source TEXT NOT NULL CHECK (source IN ('seed','added')),
 last_sign_in_at TIMESTAMPTZ,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS console_sessions (
 token_hash BYTEA PRIMARY KEY CHECK (length(token_hash) = 32),
 subject TEXT NOT NULL CHECK (subject ~ '^(gh:[1-9][0-9]*|pw:[A-Za-z0-9_.-]{1,64})$'),
 login TEXT NOT NULL CHECK (length(login) <= 64),
 role TEXT NOT NULL CHECK (role IN ('admin','operator','member')),
 method TEXT NOT NULL CHECK (method IN ('github','password')),
 csrf TEXT NOT NULL CHECK (length(csrf) BETWEEN 32 AND 64),
 expires_at TIMESTAMPTZ NOT NULL,
 revoked_at TIMESTAMPTZ,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 CHECK (expires_at > created_at)
);
CREATE INDEX IF NOT EXISTS console_sessions_expires_idx ON console_sessions (expires_at);
CREATE TABLE IF NOT EXISTS console_audit (
 id BIGSERIAL PRIMARY KEY,
 actor TEXT NOT NULL CHECK (actor ~ '^(gh:[1-9][0-9]*|pw:[A-Za-z0-9_.-]{1,64}|anonymous)$'),
 login TEXT NOT NULL DEFAULT '' CHECK (length(login) <= 64),
 action TEXT NOT NULL CHECK (action ~ '^[a-z]+\.[a-z_]+$'),
 method TEXT NOT NULL DEFAULT '' CHECK (method IN ('','github','password')),
 result TEXT NOT NULL CHECK (result ~ '^[a-z_]+$'),
 detail TEXT NOT NULL DEFAULT '' CHECK (length(detail) <= 500),
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS console_audit_created_idx ON console_audit (created_at DESC);
`

// consoleDownSQL drops the console tables. Sessions and the audit log are lost.
const consoleDownSQL = `
DROP TABLE IF EXISTS console_audit;
DROP TABLE IF EXISTS console_sessions;
DROP TABLE IF EXISTS console_users;
DELETE FROM schema_migrations WHERE name='0008_console';
`
