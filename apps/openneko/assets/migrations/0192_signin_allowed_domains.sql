-- With single sign-on, a person with no account gets one at the first
-- sign-in. This list limits that to the email domains of the company. An
-- empty list means no limit.
alter table organization add column if not exists signin_allowed_domains text[] not null default '{}';
