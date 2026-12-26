-- A part of the app, such as a form in the chat of a bot, tells the bot a
-- result with a note in the inbox. The note holds no secret.
alter table bot_inbox add column if not exists note text;
alter table bot_inbox add column if not exists note_from text;
alter table bot_inbox drop constraint if exists bot_inbox_check;
alter table bot_inbox add constraint bot_inbox_check check (num_nonnulls(workflow_run_id, observation_id, message_id, note) = 1);
