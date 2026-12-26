-- A goal is the outcome that a person wants. It has no timer: work at set
-- times is a routine of the bot. The notes of the bot on a goal stay.
drop index if exists bot_goal_due_idx;
update bot_goal set paused_reason = 'person' where paused_reason = 'no_progress';
alter table bot_goal
  drop column if exists cron,
  drop column if exists timezone,
  drop column if exists same_checks,
  drop column if exists next_check_at,
  drop column if exists last_check_at;
