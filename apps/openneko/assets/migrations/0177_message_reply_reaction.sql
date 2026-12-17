-- A message can reply to an earlier message of its thread. A person can
-- react to a bot message with one emoji. The bot reads each new reaction
-- with the next message of the person; seen_at marks a reaction it read.
alter table work_message add column if not exists reply_to_id uuid references work_message(id) on delete set null;
create index if not exists work_message_reply_to_idx on work_message (reply_to_id) where reply_to_id is not null;

create table if not exists work_message_reaction (
  message_id uuid not null references work_message(id) on delete cascade,
  org_id text not null references organization(id) on delete cascade,
  user_id text not null references app_user(id) on delete cascade,
  emoji text not null check (emoji in ('👍', '👎', '❤️', '😂', '🎉')),
  created_at timestamptz not null default now(),
  seen_at timestamptz,
  primary key (message_id, user_id)
);
