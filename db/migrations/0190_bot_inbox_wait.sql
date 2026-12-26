-- A message of the person that came in while the bot worked waits in the
-- inbox. The request id of the browser keeps a repeated send from making a
-- second message.
alter table bot_inbox add column if not exists client_request_id text;
create unique index if not exists bot_inbox_client_request on bot_inbox (bot_id, client_request_id) where client_request_id is not null;
