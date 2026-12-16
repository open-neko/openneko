-- pg_notify('person_event', json) tells each open client stream that a
-- chat, a run or a bot changed. The payload names ids only.
-- Idempotent: safe to re-run.

create or replace function notify_person_run() returns trigger as $$
begin
  perform pg_notify('person_event', json_build_object('o', NEW.org_id, 't', 'run',
    'thread', NEW.thread_id, 'run', NEW.id, 'status', NEW.status)::text);
  return NEW;
end;
$$ language plpgsql;

drop trigger if exists work_run_person_event_insert on work_run;
create trigger work_run_person_event_insert after insert on work_run
  for each row execute function notify_person_run();
drop trigger if exists work_run_person_event_status on work_run;
create trigger work_run_person_event_status after update of status on work_run
  for each row when (OLD.status is distinct from NEW.status) execute function notify_person_run();

create or replace function notify_person_message() returns trigger as $$
begin
  perform pg_notify('person_event', json_build_object('o', NEW.org_id, 't', 'message', 'thread', NEW.thread_id)::text);
  return NEW;
end;
$$ language plpgsql;

drop trigger if exists work_message_person_event on work_message;
create trigger work_message_person_event after insert on work_message
  for each row execute function notify_person_message();

create or replace function notify_person_bot() returns trigger as $$
declare
  row_org text;
  row_user text;
begin
  if TG_OP = 'DELETE' then
    row_org := OLD.org_id; row_user := OLD.owner_user_id;
  else
    row_org := NEW.org_id; row_user := NEW.owner_user_id;
  end if;
  perform pg_notify('person_event', json_build_object('o', row_org, 'u', row_user, 't', 'bots')::text);
  return null;
end;
$$ language plpgsql;

drop trigger if exists bot_person_event on bot;
create trigger bot_person_event after insert or update or delete on bot
  for each row execute function notify_person_bot();

create or replace function notify_person_chat_member() returns trigger as $$
declare
  member_bot uuid;
  row_org text;
  row_user text;
begin
  if TG_OP = 'DELETE' then member_bot := OLD.bot_id; else member_bot := NEW.bot_id; end if;
  select org_id, owner_user_id into row_org, row_user from bot where id = member_bot;
  if row_org is not null then
    perform pg_notify('person_event', json_build_object('o', row_org, 'u', row_user, 't', 'bots')::text);
  end if;
  return null;
end;
$$ language plpgsql;

drop trigger if exists chat_member_person_event on chat_member;
create trigger chat_member_person_event after insert or delete on chat_member
  for each row execute function notify_person_chat_member();
