-- Each version of the customer GraphJin configuration that OpenNeko wrote to
-- GraphJin's store. The document is encrypted with the install's secret-key,
-- because it holds the source logins.
create table if not exists graphjin_config_version (
  id            bigint generated always as identity primary key,
  store_version text not null,
  document      text not null,
  actor         text not null,
  reason        text not null,
  created_at    timestamptz not null default now()
);
