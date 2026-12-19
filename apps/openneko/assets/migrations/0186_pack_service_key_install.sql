-- An access key belongs to one install of its pack. A key of an earlier
-- install does not open a later install of the same pack.
alter table pack_service_key add column if not exists pack_install_id uuid references pack_install(id) on delete cascade;

update pack_service_key k set pack_install_id = i.id
  from pack_install i
  where k.pack_install_id is null and i.org_id = k.org_id and i.pack_id = k.pack_id
    and i.status <> 'removed' and k.created_at >= i.created_at;

update pack_service_key set revoked_at = now()
  where pack_install_id is null and revoked_at is null;

create index if not exists pack_service_key_install_idx on pack_service_key (pack_install_id);
create index if not exists pack_service_key_person_user_idx on pack_service_key_person (user_id);
