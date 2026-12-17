-- A bot can react to a message of its person with one emoji, in place of a
-- written answer. Each bot has one reaction on a message.
create table if not exists work_message_bot_reaction (
  message_id uuid not null references work_message(id) on delete cascade,
  org_id text not null references organization(id) on delete cascade,
  bot_id uuid not null references bot(id) on delete cascade,
  emoji text not null check (emoji in ('👍', '👎', '❤️', '😂', '🎉')),
  created_at timestamptz not null default now(),
  primary key (message_id, bot_id)
);

create or replace function notify_person_bot_reaction() returns trigger as $$
declare
  row_message uuid;
  row_bot uuid;
  row_org text;
  row_user text;
  row_thread uuid;
begin
  if TG_OP = 'DELETE' then
    row_message := OLD.message_id; row_bot := OLD.bot_id;
  else
    row_message := NEW.message_id; row_bot := NEW.bot_id;
  end if;
  select org_id, owner_user_id into row_org, row_user from bot where id = row_bot;
  select thread_id into row_thread from work_message where id = row_message;
  if row_thread is not null and row_org is not null then
    perform pg_notify('person_event', json_build_object('o', row_org, 'u', row_user, 't', 'reactions', 'thread', row_thread)::text);
  end if;
  return null;
end;
$$ language plpgsql;

drop trigger if exists work_message_bot_reaction_person_event on work_message_bot_reaction;
create trigger work_message_bot_reaction_person_event after insert or update or delete on work_message_bot_reaction
  for each row execute function notify_person_bot_reaction();
