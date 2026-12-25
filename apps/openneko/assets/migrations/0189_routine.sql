-- A routine is a workflow that a bot holds. Its run works in the background
-- as before. The result then goes to the inbox of the bot: of each run when
-- report is always, of a run that needs the person when report is
-- when_needed. A workflow with no bot runs as before.
alter table workflow_definition
  add column if not exists bot_id uuid references bot(id) on delete cascade,
  add column if not exists once boolean not null default false,
  add column if not exists report text not null default 'always' check (report in ('always', 'when_needed'));

-- What waits for a bot: the result of a run, the output that an observation
-- points at, or a message of a group chat that names the bot. One turn of
-- the bot takes the results that wait; a message gets a turn in its chat.
create table if not exists bot_inbox (
  id uuid primary key default gen_random_uuid(),
  org_id text not null references organization(id) on delete cascade,
  bot_id uuid not null references bot(id) on delete cascade,
  workflow_run_id uuid references workflow_run(id) on delete cascade,
  observation_id uuid references observation(id) on delete cascade,
  message_id uuid references work_message(id) on delete cascade,
  created_at timestamptz not null default now(),
  taken_run_id uuid references work_run(id) on delete set null,
  taken_at timestamptz,
  check (num_nonnulls(workflow_run_id, observation_id, message_id) = 1)
);

create unique index if not exists bot_inbox_run_unique on bot_inbox (bot_id, workflow_run_id) where workflow_run_id is not null;
create unique index if not exists bot_inbox_observation_unique on bot_inbox (bot_id, observation_id) where observation_id is not null;
create unique index if not exists bot_inbox_message_unique on bot_inbox (bot_id, message_id) where message_id is not null;
create index if not exists bot_inbox_waiting_idx on bot_inbox (bot_id, created_at) where taken_at is null;

create index if not exists workflow_definition_bot_idx
  on workflow_definition (bot_id) where bot_id is not null;

-- Each timed routine of a bot becomes a workflow that the bot holds. The
-- old table stays, empty.
insert into workflow_definition (org_id, owner_user_id, name, steps, cron, cron_timezone, cron_enabled, enabled, bot_id, once,
  created_by_thread_id, created_at, updated_at)
select r.org_id, b.owner_user_id,
  left(r.instruction, 100) || case when row_number() over (partition by r.org_id, b.owner_user_id, left(r.instruction, 100)
      order by r.created_at, r.id) > 1 or exists (select 1 from workflow_definition w where w.org_id = r.org_id
      and w.owner_user_id = b.owner_user_id and w.name = left(r.instruction, 100))
    then ' (' || left(r.id::text, 8) || ')' else '' end,
  jsonb_build_array(jsonb_build_object('id', 'step-1', 'description', r.instruction)),
  r.cron, r.timezone, true, r.enabled, r.bot_id, r.once, b.thread_id, r.created_at, now()
from bot_routine r join bot b on b.id = r.bot_id
where not r.once or r.next_fire_at is not null;

update workflow_definition set origin_id = id where origin_id is null and bot_id is not null;

delete from bot_routine;
