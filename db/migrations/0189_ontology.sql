-- The ontology of a company: its concepts, the relationships between them
-- and its metrics. An item points to the data and holds no records. The
-- company row holds one line on what the company does.
create table if not exists ontology_item (
  id uuid primary key default gen_random_uuid(),
  org_id text not null references organization(id) on delete cascade,
  kind text not null check (kind in ('company', 'concept', 'relationship', 'metric')),
  name text not null,
  aliases text[] not null default '{}',
  meaning text not null default '',
  detail jsonb not null default '{}',
  basis text not null default 'guess' check (basis in ('checked', 'person', 'guess')),
  embedding vector(384),
  embedding_model text,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

create unique index if not exists ontology_item_name_idx on ontology_item (org_id, kind, lower(name));

create table if not exists ontology_settings (
  org_id text primary key references organization(id) on delete cascade,
  enabled boolean not null default true,
  updated_at timestamptz not null default now()
);
