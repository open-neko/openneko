-- The access key that started a door task. Only that key reads or continues
-- the task.
alter table work_thread add column if not exists pack_service_key_id uuid;
