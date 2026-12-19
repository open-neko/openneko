-- The state of the whole install, for every organization: the last answer of
-- the release feed, the update that the admins dismissed, and the last tick
-- of an outside scheduler. Only openneko web writes it.
create table if not exists install_state (
  name text primary key,
  value jsonb not null default '{}'::jsonb,
  updated_at timestamptz not null default now()
);
