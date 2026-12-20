-- The currency of the money that a change set moves. The daily money limit
-- adds only the changes of one currency. A change with no known currency
-- counts in every sum.
alter table action_changeset add column if not exists projected_currency text;
