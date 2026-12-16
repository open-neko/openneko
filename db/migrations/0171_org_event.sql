-- More notices on person_event: a workflow run, an approval or the build of
-- the business profile changed. Each notice names the organization and the
-- type only; a client reads the change through the API.
-- Idempotent: safe to re-run.

create or replace function notify_org_event() returns trigger as $$
declare
  row_org text;
begin
  if TG_OP = 'DELETE' then row_org := OLD.org_id; else row_org := NEW.org_id; end if;
  perform pg_notify('person_event', json_build_object('o', row_org, 't', TG_ARGV[0])::text);
  return null;
end;
$$ language plpgsql;

drop trigger if exists workflow_run_org_event on workflow_run;
create trigger workflow_run_org_event after insert or update or delete on workflow_run
  for each row execute function notify_org_event('workflow_runs');

drop trigger if exists action_request_org_event on action_request;
create trigger action_request_org_event after insert or update or delete on action_request
  for each row execute function notify_org_event('approvals');

drop trigger if exists action_execution_org_event on action_execution;
create trigger action_execution_org_event after insert or update on action_execution
  for each row execute function notify_org_event('approvals');

drop trigger if exists processing_job_org_event on processing_job;
create trigger processing_job_org_event after insert or update on processing_job
  for each row when (NEW.kind in ('business_profile_build', 'industry_insights_build', 'bootstrap_metrics_build', 'metric_refresh'))
  execute function notify_org_event('profile');

drop trigger if exists customer_profile_org_event on customer_profile;
create trigger customer_profile_org_event after insert or update on customer_profile
  for each row execute function notify_org_event('profile');

drop trigger if exists onboarding_wizard_org_event on onboarding_wizard;
create trigger onboarding_wizard_org_event after insert or update on onboarding_wizard
  for each row execute function notify_org_event('profile');
