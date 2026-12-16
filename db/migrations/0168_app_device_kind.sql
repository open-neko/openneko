-- A token of a person's own app acts as the person. A door token is for a
-- script: it cannot read the vault or use the person's computer.
-- Idempotent: safe to re-run.

alter table app_device add column if not exists kind text not null default 'door';
alter table app_device drop constraint if exists app_device_kind_check;
alter table app_device add constraint app_device_kind_check check (kind in ('door', 'app'));
