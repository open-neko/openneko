-- A routine can run at one time only. The server removes it after that run starts.
alter table bot_routine add column if not exists once boolean not null default false;
