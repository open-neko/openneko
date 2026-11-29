-- The assumptions about the data that a workflow's gather plan rests on.
-- Each is proposed to an admin as a team memory: [{"text", "proposalId"}].
alter table workflow_gather add column if not exists assumptions jsonb not null default '[]'::jsonb;
