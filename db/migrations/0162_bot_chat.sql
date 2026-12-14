-- A bot answers in its own chat and gives company work to the server agent.
-- A server thread that a bot started names the bot and the bot turn. A run
-- is a server agent run or a bot turn.
alter table work_thread add column if not exists origin_bot_id uuid references bot(id) on delete set null;
alter table work_thread add column if not exists origin_run_id uuid references work_run(id) on delete set null;
create index if not exists work_thread_origin_bot_idx on work_thread (origin_bot_id) where origin_bot_id is not null;

alter table work_run add column if not exists kind text not null default 'agent';
alter table work_run drop constraint if exists work_run_kind_check;
alter table work_run add constraint work_run_kind_check check (kind in ('agent', 'bot'));
