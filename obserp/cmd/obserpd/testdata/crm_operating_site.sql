create function pg_temp.crm_id(n int) returns uuid language sql immutable as $$
  select ('c0630000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values
  (pg_temp.crm_id(1),'CRM site test','crm-site-test'),(pg_temp.crm_id(2),'Other CRM','other-crm');
insert into auth.users(id,email,email_confirmed_at) select pg_temp.crm_id(n),'crm'||n||'@synthetic.invalid',now() from generate_series(10,15) n;
insert into public.memberships(org_id,user_id,role) select pg_temp.crm_id(1),pg_temp.crm_id(n),
  (case when n in (10,11) then 'owner' else 'member' end)::public.role_enum from generate_series(10,13) n;
insert into public.memberships(org_id,user_id,role) values(pg_temp.crm_id(2),pg_temp.crm_id(14),'owner');
insert into public.memberships(org_id,user_id,role)
  values(pg_temp.crm_id(2),pg_temp.crm_id(10),'owner'),(pg_temp.crm_id(2),pg_temp.crm_id(11),'owner');
insert into public.memberships(org_id,user_id,role) values(pg_temp.crm_id(1),pg_temp.crm_id(15),'member');
delete from public.user_roles where user_id in (pg_temp.crm_id(12),pg_temp.crm_id(13),pg_temp.crm_id(15));
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.crm_id(1),pg_temp.crm_id(12),'telesale'),(pg_temp.crm_id(1),pg_temp.crm_id(13),'crm_manager'),
  (pg_temp.crm_id(1),pg_temp.crm_id(15),'telesale'),(pg_temp.crm_id(1),pg_temp.crm_id(15),'buyer');
insert into public.org_sites(org_id,site_code,name) select pg_temp.crm_id(1),s,s from unnest(array['MAIN','NORTH','SOUTH','DEPOT']) s;
update public.org_sites set parent_site_code='MAIN' where org_id=pg_temp.crm_id(1) and site_code in ('NORTH','SOUTH');
insert into public.org_sites(org_id,site_code,name) values(pg_temp.crm_id(2),'NORTH','Other North');
select set_config('request.jwt.claim.sub',pg_temp.crm_id(10)::text,true);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes) values
  (pg_temp.crm_id(1),pg_temp.crm_id(12),'telesale','{NORTH,SOUTH}'),
  (pg_temp.crm_id(1),pg_temp.crm_id(13),'crm_manager','{NORTH,SOUTH}'),
  (pg_temp.crm_id(2),pg_temp.crm_id(14),'owner','{NORTH}'),
  (pg_temp.crm_id(1),pg_temp.crm_id(15),'telesale','{NORTH}'),(pg_temp.crm_id(1),pg_temp.crm_id(15),'buyer','{SOUTH}');
select set_config('request.jwt.claim.sub',pg_temp.crm_id(11)::text,true);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where org_id in (pg_temp.crm_id(1),pg_temp.crm_id(2));
insert into auth.sessions(id,user_id,aal,not_after) select pg_temp.crm_id(n+100),pg_temp.crm_id(n),'aal1',now()+interval '1 hour' from generate_series(12,15) n;
create temp table crm_examples(n int, label text, site text, org int, owner_n int) on commit drop;
insert into crm_examples values(1,'North','NORTH',1,12),(2,'South','SOUTH',1,12),(3,'Shared',null,1,null),
  (4,'Private','NORTH',1,13),(5,'Foreign','NORTH',2,14),(6,'Depot','DEPOT',1,12);
insert into public.clients(org_id,id,name,site_code,owner)
  select pg_temp.crm_id(org),pg_temp.crm_id(20+n),'Client-'||label,site,pg_temp.crm_id(owner_n) from crm_examples;
insert into public.deals(org_id,id,title,site_code,owner,client_id)
  select pg_temp.crm_id(org),pg_temp.crm_id(30+n),'Deal-'||label,site,pg_temp.crm_id(owner_n),pg_temp.crm_id(20+n) from crm_examples;
insert into public.contacts(org_id,id,client_id,name,phone,email,tags)
  select pg_temp.crm_id(org),pg_temp.crm_id(40+n),pg_temp.crm_id(20+n),'Contact-'||label,'081111100'||n,'same@synthetic.invalid',array['tag-'||lower(label)] from crm_examples;
insert into public.inbox_threads(org_id,id,title,site_code,assigned_to,contact_id)
  select pg_temp.crm_id(org),pg_temp.crm_id(50+n),'Thread-'||label,site,pg_temp.crm_id(owner_n),pg_temp.crm_id(40+n) from crm_examples;
-- A site-specific source linked to a shared contact must never contribute tags on its sibling.
insert into public.inbox_threads(org_id,title,site_code,contact_id,tags,order_reference) values
  (pg_temp.crm_id(1),'Thread-SouthShared','SOUTH',pg_temp.crm_id(43),'{sibling-tag}','Order-South');
insert into public.customer_segments(org_id,name,criteria) values
  (pg_temp.crm_id(1),'Workspace contacts','{}'),(pg_temp.crm_id(1),'Thread tag','{"tags":["sibling-tag"]}');
insert into public.telesale_queue(org_id,contact_id,agent_id,priority)
  select pg_temp.crm_id(1),pg_temp.crm_id(40+n),pg_temp.crm_id(12),10 from generate_series(1,4) n;
insert into public.telesale_calls(org_id,contact_id,agent_id,number)
  select pg_temp.crm_id(1),pg_temp.crm_id(40+n),pg_temp.crm_id(12),'081111100'||n from generate_series(1,4) n;
insert into public.clients(org_id,name,site_code,owner) select pg_temp.crm_id(1),'AAA outside page '||n,'SOUTH',pg_temp.crm_id(12) from generate_series(1,201) n;

-- Collect stats for the bulk fixture so segment queries can plan client lookups
-- without waiting for autoanalyze on the freshly cloned database.
analyze public.clients;

insert into public.inbox_connections(id,org_id,channel) values(pg_temp.crm_id(70),pg_temp.crm_id(1),'meta');
insert into public.inbox_identities(org_id,connection_id,thread_id,user_id,conversation_id,email)
  select pg_temp.crm_id(1),pg_temp.crm_id(70),pg_temp.crm_id(50+n),'user-'||n,'conv-'||n,'same@synthetic.invalid'
  from generate_series(1,4) n;
