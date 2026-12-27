-- The line that greets a person on the home screen. The bot that owns the
-- home writes it again when the day, the hour or the state of a coworker
-- changes; basis names the state that the line was written for.
create table if not exists person_home_line (
  org_id text not null,
  user_id text not null,
  basis text not null,
  line text not null default '',
  started_at timestamptz not null default now(),
  primary key (org_id, user_id)
);
