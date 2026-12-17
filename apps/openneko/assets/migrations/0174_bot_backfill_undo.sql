-- Migration 0113 made one bot for each old chat thread. A thread is not a
-- bot, so remove each of those bots that nobody changed since. The thread
-- and its messages stay.

do $$
begin
  if to_regclass('schema_migrations') is null then
    return;
  end if;
  delete from bot b
  using schema_migrations m
  where m.name = '0113_bot_backfill.sql'
    and b.updated_at = m.applied_at
    and not b.is_default
    and b.instructions = ''
    and not exists (select 1 from bot_routine r where r.bot_id = b.id)
    and not exists (select 1 from bot_rule r where r.bot_id = b.id)
    and not exists (select 1 from bot_memory n where n.bot_id = b.id)
    and not exists (select 1 from subscription s where s.bot_id = b.id)
    and not exists (select 1 from chat_member c where c.bot_id = b.id);
end $$;
