-- A change of a reaction tells the open chats of the person who reacted.
create or replace function notify_person_reaction() returns trigger as $$
declare
  row_message uuid;
  row_org text;
  row_user text;
  row_thread uuid;
begin
  if TG_OP = 'DELETE' then
    row_message := OLD.message_id; row_org := OLD.org_id; row_user := OLD.user_id;
  else
    row_message := NEW.message_id; row_org := NEW.org_id; row_user := NEW.user_id;
  end if;
  select thread_id into row_thread from work_message where id = row_message;
  if row_thread is not null then
    perform pg_notify('person_event', json_build_object('o', row_org, 'u', row_user, 't', 'reactions', 'thread', row_thread)::text);
  end if;
  return null;
end;
$$ language plpgsql;

drop trigger if exists work_message_reaction_person_event on work_message_reaction;
create trigger work_message_reaction_person_event after insert or delete on work_message_reaction
  for each row execute function notify_person_reaction();
drop trigger if exists work_message_reaction_person_event_emoji on work_message_reaction;
create trigger work_message_reaction_person_event_emoji after update of emoji on work_message_reaction
  for each row when (OLD.emoji is distinct from NEW.emoji) execute function notify_person_reaction();
