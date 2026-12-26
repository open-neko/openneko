-- With single sign-on, a person with no account gets one at the first
-- sign-in. This list limits that to the email domains of the company.
alter table organization add column if not exists signin_allowed_domains text[] not null default '{}';

-- Sign-in needs at least one domain. An install where people already sign in
-- starts with the domains of those people, so nobody loses access.
update organization o set signin_allowed_domains = d.domains
from (select org_id, array_agg(distinct lower(split_part(email, '@', 2))) as domains from app_user
      where sub is not null and email like '%@%' and email not like '%@solo.openneko.invalid' group by org_id) d
where d.org_id = o.id and o.signin_allowed_domains = '{}';
