-- A vault item can hold several named values, such as an API key or a
-- payment card. fields lists each value's name and label, and whether it is
-- a secret. The values stay encrypted in secret. A site login keeps fields empty.
alter table user_vault_item add column if not exists fields jsonb not null default '[]'::jsonb;
