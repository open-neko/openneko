-- The gather plan of a workflow: the read calls that OpenNeko learned from
-- the workflow's earlier runs. They run before the agent turn.
-- status: none, trial (in use, under test), active, rejected.
create table if not exists workflow_gather (
  workflow_id uuid primary key references workflow_definition(id) on delete cascade,
  org_id text not null references organization(id) on delete cascade,
  enabled boolean not null default true,
  status text not null default 'none' check (status in ('none', 'trial', 'active', 'rejected')),
  source_hash text,
  plan jsonb,
  attempts integer not null default 0,
  last_error text,
  baseline jsonb,
  stats jsonb not null default '{}'::jsonb,
  learning_started_at timestamptz,
  learned_at timestamptz,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);
