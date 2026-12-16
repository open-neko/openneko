-- A person who takes over their computer holds it until this time. The
-- tools of their bots wait while the hold is live.
-- Idempotent: safe to re-run.

create table if not exists user_computer_hold (
  org_id text not null references organization(id) on delete cascade,
  user_id text not null references app_user(id) on delete cascade,
  held_until timestamptz not null,
  primary key (org_id, user_id)
);
