-- OAuth sign-in for the MCP endpoint. A client that a person approves
-- becomes a row in app_device. Only a SHA-256 digest of each code and each
-- token is stored.
-- Idempotent: safe to re-run.

alter table app_device add column if not exists oauth_client_id text;

create table if not exists oauth_client (
  id text primary key,
  org_id text not null references organization(id) on delete cascade,
  name text not null,
  redirect_uris jsonb not null,
  created_at timestamptz not null default now()
);

create index if not exists oauth_client_org_idx on oauth_client (org_id, created_at);

create table if not exists oauth_code (
  digest text primary key,
  org_id text not null references organization(id) on delete cascade,
  user_id text not null references app_user(id) on delete cascade,
  client_id text not null,
  client_name text not null,
  redirect_uri text not null,
  code_challenge text not null,
  expires_at timestamptz not null
);

create table if not exists oauth_token (
  digest text primary key,
  device_id uuid not null references app_device(id) on delete cascade,
  kind text not null check (kind in ('access', 'refresh')),
  expires_at timestamptz not null,
  used_at timestamptz
);

create index if not exists oauth_token_device_idx on oauth_token (device_id);
