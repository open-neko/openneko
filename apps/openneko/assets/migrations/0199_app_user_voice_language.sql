-- The language that a person speaks to OpenNeko in. Null follows the browser.
alter table app_user add column if not exists voice_language text
  check (voice_language in ('en', 'ar'));

-- Sends a spoken message when the person stops talking.
alter table app_user add column if not exists voice_auto_send boolean not null default true;
