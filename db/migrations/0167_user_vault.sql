-- A person's site logins for their bots. The secret is encrypted (enc:v1).
-- No route returns it.
create table if not exists user_vault_item (
  id uuid primary key default gen_random_uuid(),
  org_id text not null references organization(id) on delete cascade,
  user_id text not null references app_user(id) on delete cascade,
  site text not null,
  login text not null,
  secret text not null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

create unique index if not exists user_vault_item_login_idx
  on user_vault_item (org_id, user_id, site, lower(login));
