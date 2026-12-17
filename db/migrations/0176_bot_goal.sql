-- A goal is one paragraph: an outcome that a bot reaches or keeps for its
-- person, with the measure and the approach. The bot rewrites it as it
-- learns. The bot checks the goal at times that it picks, or at the times
-- of a cron expression that it agreed with its person. level 2: the bot asks before each action.
-- level 3: the bot acts where a go_ahead rule covers the action.
-- state offered: the bot offered to keep the outcome, and the person has
-- not answered yet.
create table if not exists bot_goal (
  id uuid primary key default gen_random_uuid(),
  org_id text not null references organization(id) on delete cascade,
  bot_id uuid not null references bot(id) on delete cascade,
  text text not null,
  cron text not null default '',
  timezone text not null default 'UTC',
  level int not null default 2 check (level in (2, 3)),
  state text not null default 'active' check (state in ('offered', 'active', 'paused', 'done')),
  origin text not null default 'person' check (origin in ('person', 'bot')),
  ended_as text not null default '' check (ended_as in ('', 'met', 'dropped', 'refused')),
  paused_reason text not null default '' check (paused_reason in ('', 'person', 'no_progress')),
  same_checks int not null default 0,
  next_check_at timestamptz,
  last_check_at timestamptz,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

create index if not exists bot_goal_bot_idx on bot_goal (bot_id, created_at);
create index if not exists bot_goal_due_idx on bot_goal (next_check_at) where state = 'active';

create table if not exists bot_goal_progress (
  id bigint generated always as identity primary key,
  org_id text not null references organization(id) on delete cascade,
  goal_id uuid not null references bot_goal(id) on delete cascade,
  text text not null,
  moved boolean not null,
  value double precision,
  created_at timestamptz not null default now()
);

create index if not exists bot_goal_progress_goal_idx on bot_goal_progress (goal_id, id desc);

-- A bot asks its person for standing authority with a form in the chat.
-- The answer of the person, and no model, grants it.
create table if not exists bot_authority_request (
  id uuid primary key default gen_random_uuid(),
  org_id text not null references organization(id) on delete cascade,
  bot_id uuid not null references bot(id) on delete cascade,
  goal_id uuid not null references bot_goal(id) on delete cascade,
  text text not null,
  state text not null default 'pending' check (state in ('pending', 'allowed', 'declined')),
  created_at timestamptz not null default now(),
  decided_at timestamptz
);

create or replace function notify_person_bot_part() returns trigger as $$
declare
  part_bot uuid;
  row_org text;
  row_user text;
begin
  if TG_OP = 'DELETE' then part_bot := OLD.bot_id; else part_bot := NEW.bot_id; end if;
  select org_id, owner_user_id into row_org, row_user from bot where id = part_bot;
  if row_org is not null then
    perform pg_notify('person_event', json_build_object('o', row_org, 'u', row_user, 't', 'bots')::text);
  end if;
  return null;
end;
$$ language plpgsql;

drop trigger if exists bot_goal_person_event on bot_goal;
create trigger bot_goal_person_event after insert or update or delete on bot_goal
  for each row execute function notify_person_bot_part();
