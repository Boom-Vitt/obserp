begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.rp_id(n int) returns uuid language sql immutable as $$
  select ('b2590000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id) select pg_temp.rp_id(n) from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.rp_id(10),'Example Co., Ltd.','example-ropa-a'),
  (pg_temp.rp_id(11),'Example Other Co., Ltd.','example-ropa-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.rp_id(10),pg_temp.rp_id(1),'owner'),
  (pg_temp.rp_id(10),pg_temp.rp_id(2),'admin'),
  (pg_temp.rp_id(10),pg_temp.rp_id(3),'member'),
  (pg_temp.rp_id(11),pg_temp.rp_id(4),'owner');
-- Workspace A keeps only a telesale agent role, so its enabled modules are that role's modules.
delete from public.user_roles where org_id=pg_temp.rp_id(10);
insert into public.user_roles(org_id,user_id,role_key) values (pg_temp.rp_id(10),pg_temp.rp_id(3),'telesale');
insert into public.roles(key,name_en,name_th,base_role,position,org_id) values
  ('custom_259000000001','Example Local Role','Example Local Role','member',100,pg_temp.rp_id(10)),
  ('custom_259000000002','Example Foreign Role','Example Foreign Role','member',101,pg_temp.rp_id(11));
insert into public.role_permissions(role_key,permission_key) values
  ('custom_259000000001','telesale:access'),('custom_259000000002','telesale:access');
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.rp_id(10),pg_temp.rp_id(3),'custom_259000000001'),
  (pg_temp.rp_id(11),pg_temp.rp_id(4),'custom_259000000002');
insert into public.telesale_settings(org_id,retention_days) values (pg_temp.rp_id(10),180);
insert into public.privacy_retention(org_id,purpose,days,review_ref,approved_by) values
  (pg_temp.rp_id(10),'example_support',365,'EXAMPLE-REVIEW-1',pg_temp.rp_id(1)),
  (pg_temp.rp_id(11),'example_other',30,'EXAMPLE-REVIEW-2',pg_temp.rp_id(4));
insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref) values
  (pg_temp.rp_id(10),pg_temp.rp_id(20),'example_newsletter',true,false,'EXAMPLE-NOTICE-1'),
  (pg_temp.rp_id(10),pg_temp.rp_id(21),'example_newsletter',false,false,'EXAMPLE-NOTICE-1'),
  (pg_temp.rp_id(11),pg_temp.rp_id(22),'example_other',true,false,'EXAMPLE-NOTICE-2');
insert into public.personal_data_retention(org_id,category,retain_days) values
  (pg_temp.rp_id(10),'assistant_threads',365),(pg_temp.rp_id(10),'former_members',730),(pg_temp.rp_id(11),'leads',30);
insert into public.privacy_processors(org_id,processor_ref,purpose,legal_basis_ref,agreement_ref,data_classes) values
  (pg_temp.rp_id(10),'Example Hosting Ltd.','example_hosting','EXAMPLE-BASIS-1','EXAMPLE-AGREEMENT-1',array['personal']);

insert into public.dsr_requests(id,org_id,request_type,received_on,channel,subject,due_on,status,
  verification_status,verified_by,verified_at,outcome,outcome_reason,closed_at,created_by)
select pg_temp.rp_id(n),pg_temp.rp_id(case when n=53 then 11 else 10 end),'erasure','2027-01-01','Example form',
  '{"name":"EXAMPLE_PRIVATE_SUBJECT"}'::jsonb,'2027-01-31','closed','verified',
  pg_temp.rp_id(case when n=53 then 4 else 1 end),'2027-01-02T00:00:00Z',
  case when n=52 then 'fulfilled' when n=51 then 'partly_fulfilled' else 'refused' end,
  case when n=52 then null when n=53 then 'EXAMPLE_FOREIGN_REASON' else 'Example accounting evidence retained' end,
  '2027-02-01T03:00:00Z'::timestamptz + (n-50)*interval '1 day',pg_temp.rp_id(case when n=53 then 4 else 1 end)
from generate_series(50,53) n;

select is((select count(*) from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
  left join public.privacy_classification r on r.table_name=c.relname and r.column_name=a.attname
  where n.nspname='public' and c.relname='ropa_versions' and r.table_name is null),0::bigint,'every processing record column is classified');
select ok(not has_function_privilege('anon','public.ropa_command(uuid,text,jsonb)','execute'),'anonymous command access denied');
select ok(not has_function_privilege('service_role','public.ropa_command(uuid,text,jsonb)','execute'),'service role cannot run the command');

set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rp_id(3),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select * from public.ropa_versions$$,'42501',null,'versions have no direct read');
select throws_ok(format($$select public.ropa_command(%L,'draft')$$,pg_temp.rp_id(10)),'42501',null,'a member cannot open the record');
select throws_ok(format($$select public.ropa_command(%L,'save','{"entries":{}}')$$,pg_temp.rp_id(10)),'42501',null,'a member cannot save the record');

select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rp_id(4),'role','authenticated','aal','aal1')::text,true);
select throws_ok(format($$select public.ropa_command(%L,'draft')$$,pg_temp.rp_id(10)),'42501',null,'another workspace owner cannot open the record');

select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rp_id(2),'role','authenticated','aal','aal1')::text,true);
create temp table rp_draft as select public.ropa_command(pg_temp.rp_id(10),'draft') as d;
grant select on rp_draft to authenticated;
select is((select d->>'controller' from rp_draft),'Example Co., Ltd.','controller is the workspace name');
select ok((select d->'modules' ? 'telesale' from rp_draft),'a module granted by an assigned role is enabled');
select ok((select not d->'modules' ? 'payroll' and not d->'modules' ? 'purchases' from rp_draft),'modules no assigned role grants are omitted');
select is((select d->'telesaleRetentionDays' from rp_draft),'180'::jsonb,'telesale retention matches the workspace setting');
select is((select d->'retention' from rp_draft),'[{"purpose":"example_support","days":365}]'::jsonb,'retention policies are this workspace''s only');
select is((select d->'personalDataRetention' from rp_draft),'[{"category":"assistant_threads","days":365},{"category":"former_members","days":730}]'::jsonb,
  'personal data retention periods are this workspace''s only');
select is((select d->'consents' from rp_draft),'[{"purpose":"example_newsletter","granted":1,"withdrawn":1}]'::jsonb,'consent purposes are counted, without subjects');
select is((select d->'processors'->0->>'processorRef' from rp_draft),'Example Hosting Ltd.','processors are listed');
select is((select d->'researchExports' from rp_draft),'[]'::jsonb,'no research export means an empty list');
select is((select d->'saved' from rp_draft),'null'::jsonb,'nothing saved yet');
select is((select jsonb_array_length(d->'refusedRequests') from rp_draft),2,'only refused and partly fulfilled requests are included');
select ok((select d->'refusedRequests' @> '[{"outcome":"refused"},{"outcome":"partly_fulfilled"}]'::jsonb from rp_draft),'both refusal outcomes are recorded');
select ok((select d::text not like '%EXAMPLE_PRIVATE_SUBJECT%' from rp_draft),'DSR subject identifiers are not copied into ROPA');
select ok((select d::text not like '%EXAMPLE_FOREIGN_REASON%' from rp_draft),'another workspace refusal reason is not copied into ROPA');
select ok((select jsonb_array_length(d->'roles')>0 and d->'roles'->0 ? 'modules' from rp_draft),'roles carry their modules');
select ok((select d->'roles' @> '[{"key":"custom_259000000001"}]'::jsonb from rp_draft),'assigned workspace custom roles are listed');
select ok((select not d->'roles' @> '[{"key":"custom_259000000002"}]'::jsonb from rp_draft),'foreign workspace custom roles are omitted');
select is((select jsonb_array_length(d->'roles') from rp_draft),2,'unassigned roles are omitted');

select throws_ok(format($$select public.ropa_command(%L,'save','{"entries":{"crm":{"unknown":"x"}}}')$$,pg_temp.rp_id(10)),'22023',null,'unknown fields are rejected');
select throws_ok(format($$select public.ropa_command(%L,'save','{"entries":{"Bad Key":{}}}')$$,pg_temp.rp_id(10)),'22023',null,'invalid row keys are rejected');
select throws_ok(format($$select public.ropa_command(%L,'save',%L)$$,pg_temp.rp_id(10),jsonb_build_object('entries',jsonb_build_object('crm',jsonb_build_object('purpose',repeat('x',1001))))),'22023',null,'long text is rejected');
select throws_ok(format($$select public.ropa_command(%L,'save','{}')$$,pg_temp.rp_id(10)),'22023',null,'missing entries are rejected');
select throws_ok(format($$select public.ropa_command(%L,'delete')$$,pg_temp.rp_id(10)),'22023',null,'unknown commands are rejected');

select is((select public.ropa_command(pg_temp.rp_id(10),'save','{"entries":{"crm":{"purpose":"Example purpose"}}}')->'version'),'1'::jsonb,'first save is version 1');
select is((select public.ropa_command(pg_temp.rp_id(10),'save','{"entries":{"crm":{"purpose":"Example purpose 2"}}}')->'version'),'2'::jsonb,'each save adds a version');
select is((select public.ropa_command(pg_temp.rp_id(10),'draft')->'saved'->'entries'),'{"crm":{"purpose":"Example purpose 2"}}'::jsonb,'the draft carries the latest saved edits');
select is((select public.ropa_command(pg_temp.rp_id(10),'draft')->'saved'->'version'),'2'::jsonb,'the draft carries the latest version');

-- A settings row with no period means recordings are kept until deleted by hand.
reset role;
update public.memberships set deactivated_at=now() where org_id=pg_temp.rp_id(10) and user_id=pg_temp.rp_id(3);
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rp_id(1),'role','authenticated','aal','aal1')::text,true);
select is((select public.ropa_command(pg_temp.rp_id(10),'draft')->'modules'),'[]'::jsonb,'deactivated members do not enable modules');
select is((select public.ropa_command(pg_temp.rp_id(10),'draft')->'roles'),'[]'::jsonb,'deactivated members do not grant access roles');
reset role;
update public.memberships set deactivated_at=null where org_id=pg_temp.rp_id(10) and user_id=pg_temp.rp_id(3);
update public.telesale_settings set retention_days=null where org_id=pg_temp.rp_id(10);
select is((select count(*) from public.ropa_versions where org_id=pg_temp.rp_id(10)),2::bigint,'both versions are kept');
select is((select count(*) from public.audit_log where org_id=pg_temp.rp_id(10) and entity='ropa' and action='saved'),2::bigint,'each save is audited');
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rp_id(1),'role','authenticated','aal','aal1')::text,true);
select is((select public.ropa_command(pg_temp.rp_id(10),'draft')->'telesaleRetentionDays'),'null'::jsonb,'no automatic deletion is reported as null');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rp_id(4),'role','authenticated','aal','aal1')::text,true);
select is((select public.ropa_command(pg_temp.rp_id(11),'draft')->'telesaleRetentionDays'),'90'::jsonb,'no settings row reports the 90-day default');
select is((select public.ropa_command(pg_temp.rp_id(11),'draft')->'saved'),'null'::jsonb,'another workspace sees none of the saved versions');
select is((select jsonb_array_length(public.ropa_command(pg_temp.rp_id(11),'draft')->'refusedRequests')),1,'another workspace sees only its own refusal');
select is((select public.ropa_command(pg_temp.rp_id(11),'draft')->'personalDataRetention'),'[{"category":"leads","days":30}]'::jsonb,'another workspace sees only its own periods');

select * from finish();
rollback;
