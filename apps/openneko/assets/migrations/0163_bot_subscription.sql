-- A bot can own a subscription: it wakes when a workflow that it watches
-- writes an output. A subscription has one owner, a workflow or a bot.
alter table subscription add column if not exists bot_id uuid references bot(id) on delete cascade;
alter table subscription alter column workflow_id drop not null;
alter table subscription drop constraint if exists subscription_owner_check;
alter table subscription add constraint subscription_owner_check check ((workflow_id is null) <> (bot_id is null));

create index if not exists subscription_bot_idx on subscription (bot_id) where bot_id is not null;

-- A rule that a person gave a bot in plain words: what the bot may do with
-- no question, and what it must ask first.
create table if not exists bot_rule (
  id uuid primary key default gen_random_uuid(),
  org_id text not null references organization(id) on delete cascade,
  bot_id uuid not null references bot(id) on delete cascade,
  kind text not null check (kind in ('go_ahead', 'ask_first')),
  text text not null,
  created_at timestamptz not null default now()
);

create index if not exists bot_rule_bot_idx on bot_rule (bot_id, created_at);
