-- Owner access answers of 2026-12-12 (item 270, G2): one organisation, no branch bindings.
-- Users: 10 owner, 11 member+buyer, 13 member+hr.
update private.authentication_policy set totp_required=false where singleton;
create function pg_temp.og_id(n int) returns uuid language sql immutable as $$
  select ('c2700000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values (pg_temp.og_id(1),'Owner grants test','owner-grants-test');
insert into auth.users(id,email,email_confirmed_at) select pg_temp.og_id(n),'g2o'||n||'@synthetic.invalid',now() from generate_series(10,13) n;
insert into public.memberships(org_id,user_id,role) select pg_temp.og_id(1),pg_temp.og_id(n),
  (case n when 10 then 'owner' else 'member' end)::public.role_enum from generate_series(10,13) n;
insert into public.user_roles(org_id,user_id,role_key)
  select pg_temp.og_id(1),pg_temp.og_id(n),k from (values (11,'buyer'),(13,'hr')) v(n,k)
on conflict do nothing;
insert into auth.sessions(id,user_id,aal,not_after) select pg_temp.og_id(n+100),pg_temp.og_id(n),'aal1',now()+interval '1 hour' from generate_series(10,13) n;
