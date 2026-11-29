-- +goose Up
CREATE TABLE auth_users (
  id            TEXT PRIMARY KEY,
  sub_self      TEXT NOT NULL UNIQUE,
  email         TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL,
  display_name  TEXT NOT NULL,
  created_at    TEXT NOT NULL
) STRICT;

CREATE TABLE auth_refresh_tokens (
  id          TEXT PRIMARY KEY,
  user_id     TEXT NOT NULL REFERENCES auth_users(id) ON DELETE CASCADE,
  family_id   TEXT NOT NULL,
  token_hash  TEXT NOT NULL UNIQUE,
  expires_at  TEXT NOT NULL,
  revoked_at  TEXT,
  replaced_by TEXT,
  created_at  TEXT NOT NULL
) STRICT;
CREATE INDEX auth_refresh_family ON auth_refresh_tokens(family_id);

CREATE TABLE auth_signing_keys (
  kid             TEXT PRIMARY KEY,
  alg             TEXT NOT NULL DEFAULT 'ES256',
  private_key_enc BLOB NOT NULL,
  public_jwk      TEXT NOT NULL,
  active_from     TEXT NOT NULL,
  retire_at       TEXT
) STRICT;

CREATE TABLE auth_api_clients (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  contact    TEXT NOT NULL,
  key_prefix TEXT NOT NULL UNIQUE,
  key_hash   TEXT NOT NULL,
  scopes     TEXT NOT NULL DEFAULT '',
  tier       TEXT NOT NULL DEFAULT 'basic' CHECK (tier IN ('basic','write','admin')),
  created_at TEXT NOT NULL,
  revoked_at TEXT
) STRICT;
-- +goose Down
DROP TABLE auth_api_clients;
DROP TABLE auth_signing_keys;
DROP TABLE auth_refresh_tokens;
DROP TABLE auth_users;
