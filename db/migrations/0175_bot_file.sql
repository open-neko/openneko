-- The files that a bot wrote or downloaded on the computer of its person.
-- All bots of a person share one workspace folder, so this table tells
-- which bot made which file.

create table if not exists bot_file (
  bot_id uuid not null references bot(id) on delete cascade,
  org_id text not null references organization(id) on delete cascade,
  path text not null,
  source text not null check (source in ('wrote', 'downloaded')),
  changed_at timestamptz not null default now(),
  primary key (bot_id, path)
);

create index if not exists bot_file_recent_idx on bot_file (bot_id, changed_at desc);
