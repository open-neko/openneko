-- A bot keeps notes about its person and their work. The newest notes go
-- into each turn of the bot.
create table if not exists bot_memory (
  id uuid primary key default gen_random_uuid(),
  org_id text not null references organization(id) on delete cascade,
  bot_id uuid not null references bot(id) on delete cascade,
  text text not null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

create index if not exists bot_memory_bot_idx on bot_memory (bot_id, updated_at desc);

-- A routine wakes a bot at set times with an instruction of its person.
create table if not exists bot_routine (
  id uuid primary key default gen_random_uuid(),
  org_id text not null references organization(id) on delete cascade,
  bot_id uuid not null references bot(id) on delete cascade,
  cron text not null,
  timezone text not null default 'UTC',
  instruction text not null,
  enabled boolean not null default true,
  next_fire_at timestamptz,
  last_fired_at timestamptz,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

create index if not exists bot_routine_bot_idx on bot_routine (bot_id, created_at);
create index if not exists bot_routine_due_idx on bot_routine (next_fire_at) where enabled;

-- A workflow that a bot chat made wrote its result into that chat. The bot
-- now watches each of those workflows, and reports the result itself.
insert into subscription (org_id, bot_id, source_kind, filter)
select distinct on (d.id) d.org_id, b.id, 'workflow_output',
  jsonb_build_object('workflow_id', d.id::text,
    'after', to_char(now() at time zone 'utc', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))
from workflow_definition d
join bot b on b.org_id = d.org_id and b.thread_id = d.created_by_thread_id
where not exists (select 1 from subscription s
  where s.bot_id = b.id and s.filter->>'workflow_id' = d.id::text)
order by d.id, b.is_default desc, b.created_at;
