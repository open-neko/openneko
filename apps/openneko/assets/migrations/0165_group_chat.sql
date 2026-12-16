-- A group chat is a thread with several bots of one person. A message
-- reaches a bot when it names the bot with @name.
create table if not exists chat_member (
  thread_id uuid not null references work_thread(id) on delete cascade,
  bot_id uuid not null references bot(id) on delete cascade,
  added_at timestamptz not null default now(),
  primary key (thread_id, bot_id)
);

create index if not exists chat_member_bot_idx on chat_member (bot_id);

-- The bot that wrote a message, and the bot that speaks in a run of a group
-- chat.
alter table work_message add column if not exists author_bot_id uuid references bot(id) on delete set null;
alter table work_run add column if not exists bot_id uuid references bot(id) on delete set null;

-- A person names a bot by its name, so each bot of a person has its own
-- name. A bot whose name another bot of the person has gets a short suffix.
with ranked as (
  select id, row_number() over (partition by org_id, owner_user_id, lower(name) order by created_at, id) as n
  from bot
)
update bot b set name = left(b.name, 34) || ' ' || substr(b.id::text, 1, 4)
from ranked r where r.id = b.id and r.n > 1;

create unique index if not exists bot_owner_name_idx on bot (org_id, owner_user_id, lower(name));
