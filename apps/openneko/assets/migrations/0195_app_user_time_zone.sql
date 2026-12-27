-- The time zone of a person, as their browser reports it. A bot reads the
-- hour of its person from it.
alter table app_user add column if not exists time_zone text;
