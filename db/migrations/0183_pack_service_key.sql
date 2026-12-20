-- An access key lets the outside service of one pack call the door of one
-- org. OpenNeko keeps only the digest of the key.
create table if not exists pack_service_key (
  id uuid primary key default gen_random_uuid(),
  org_id text not null references organization(id) on delete cascade,
  pack_id text not null,
  name text not null,
  token_prefix text not null unique,
  token_verifier text not null,
  rights text[] not null default '{}',
  expires_at timestamptz,
  created_by_user_id text references app_user(id) on delete set null,
  created_at timestamptz not null default now(),
  rotated_at timestamptz,
  last_used_at timestamptz,
  revoked_at timestamptz,
  revoked_by_user_id text references app_user(id) on delete set null
);

create index if not exists pack_service_key_org_pack_idx on pack_service_key (org_id, pack_id);

-- The people that the service of a key may act for.
create table if not exists pack_service_key_person (
  key_id uuid not null references pack_service_key(id) on delete cascade,
  user_id text not null references app_user(id) on delete cascade,
  added_at timestamptz not null default now(),
  primary key (key_id, user_id)
);

-- The events that a key sent, so a second copy of one event is refused.
create table if not exists pack_service_event (
  key_id uuid not null references pack_service_key(id) on delete cascade,
  event_id text not null,
  received_at timestamptz not null default now(),
  primary key (key_id, event_id)
);

create index if not exists pack_service_event_received_idx on pack_service_event (received_at);

-- The pack whose service posted a message into a chat.
alter table work_message add column if not exists author_pack_id text;
