-- A goal is the outcome that a person wants. It has no timer and no notes
-- of checks: work at set times is a routine of the bot.
drop index if exists bot_goal_due_idx;
drop table if exists bot_goal_progress;
update bot_goal set paused_reason = 'person' where paused_reason = 'no_progress';
alter table bot_goal
  drop column if exists cron,
  drop column if exists timezone,
  drop column if exists same_checks,
  drop column if exists next_check_at,
  drop column if exists last_check_at;
