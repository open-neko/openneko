-- The computing script of a workflow's gather plan: Python that reads the
-- plan's results and prints the figures of the output. It runs in the
-- sandbox after the plan's read calls.
alter table workflow_gather add column if not exists script text;
