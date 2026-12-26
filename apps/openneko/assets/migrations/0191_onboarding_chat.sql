-- The setup of an install ends in a chat with the default bot of the admin.
-- An install that has a business profile finished its setup before this.
alter table organization add column if not exists onboarding_done_at timestamptz;
update organization o set onboarding_done_at = now()
  where onboarding_done_at is null and exists (select 1 from customer_profile p where p.org_id = o.id);
