begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.pv_id(n int) returns uuid language sql immutable as $$
  select ('bc349000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.pv_record(n int, category text default 'health') returns jsonb language sql as $$
  select jsonb_build_object('id',pg_temp.pv_id(n),'subjectId',pg_temp.pv_id(20),'purpose','example_care','classification',category,
    'ciphertext','p1.1.'||repeat('A',16)||'.'||repeat('A',22)||'.'||repeat('A',24));
$$;
insert into auth.users(id) select pg_temp.pv_id(n) from generate_series(1,5) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
select gen_random_uuid(),id,'totp','verified',now(),now() from auth.users where id in (select pg_temp.pv_id(n) from generate_series(1,5) n);
insert into public.organizations(id,name,slug) values
  (pg_temp.pv_id(10),'Example Hospital Co., Ltd.','example-hospital-vault'),
  (pg_temp.pv_id(11),'Example Shop Co., Ltd.','example-shop-vault');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.pv_id(10),pg_temp.pv_id(1),'owner'),(pg_temp.pv_id(10),pg_temp.pv_id(2),'admin'),
  (pg_temp.pv_id(10),pg_temp.pv_id(3),'member'),(pg_temp.pv_id(11),pg_temp.pv_id(4),'owner'),
  (pg_temp.pv_id(10),pg_temp.pv_id(5),'accountant');

select is((select count(*) from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
  left join public.privacy_classification r on r.table_name=c.relname and r.column_name=a.attname
  where n.nspname='public' and c.relkind in ('r','p') and r.table_name is null),0::bigint,'every public table column has a classification; future migrations must register new columns');
select is((select classification from public.privacy_classification where table_name='org_settings' and column_name='tax_id'),'sensitive','identity field conservatively sensitive');
select is((select protection from public.privacy_classification where table_name='org_settings' and column_name='tax_id'),'unverified','legacy identity fields are not falsely declared encrypted');
select is((select protection from public.privacy_classification where table_name='privacy_vault' and column_name='ciphertext'),'application_encrypted','vault encryption status is explicit');
select ok(not has_function_privilege('anon','public.privacy_command(uuid,text,jsonb)','execute'),'anonymous command access denied');
select ok(not has_function_privilege('authenticated','public.purge_privacy_vault(integer)','execute'),'scheduled command is not a user capability');

set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pv_id(1),'role','authenticated','aal','aal2')::text,true);
select ok((select count(*) from public.privacy_classification)>0,'authenticated catalog query exposes metadata');
select throws_ok($$select * from public.privacy_vault$$,'42501',null,'no unaudited direct vault read');
select throws_ok($$select * from public.privacy_consents$$,'42501',null,'consent records are command-only');
select throws_ok($$select public.privacy_command(pg_temp.pv_id(11),'profile')$$,'42501',null,'cross-workspace access denied');
select throws_ok($$select public.privacy_command(pg_temp.pv_id(10),'write',pg_temp.pv_record(30,'personal'))$$,'42501',null,'purpose consent is required');
select lives_ok($$select public.privacy_command(pg_temp.pv_id(10),'consent',jsonb_build_object('subjectId',pg_temp.pv_id(20),'purpose','example_care','granted',true,'explicit',false,'noticeRef','synthetic-notice-r1'))$$,'capture purpose consent');
select throws_ok($$select public.privacy_command(pg_temp.pv_id(10),'write',pg_temp.pv_record(30,'personal'))$$,'22023',null,'no guessed retention schedule');
select lives_ok($$select public.privacy_command(pg_temp.pv_id(10),'retention','{"purpose":"example_care","days":30,"healthReviewed":false,"reviewRef":"synthetic-review-r1"}')$$,'approve a general policy');
select lives_ok($$select public.privacy_command(pg_temp.pv_id(10),'write',pg_temp.pv_record(30,'personal'))$$,'General permits consent-based personal storage');
select is(public.privacy_command(pg_temp.pv_id(10),'read',jsonb_build_object('id',pg_temp.pv_id(30)))->>'classification','personal','audited read returns encrypted record');
select is((select count(*) from public.audit_log where org_id=pg_temp.pv_id(10) and entity='privacy_vault' and action='read'),1::bigint,'successful read is logged');
select public.set_business_type(pg_temp.pv_id(10),'clinic','general',false);
select throws_ok($$select public.privacy_command(pg_temp.pv_id(10),'read',jsonb_build_object('id',pg_temp.pv_id(30)))$$,'42501',null,'saved Clinic type tightens existing access');
select public.privacy_command(pg_temp.pv_id(10),'consent',jsonb_build_object('subjectId',pg_temp.pv_id(20),'purpose','example_care','granted',true,'explicit',true,'noticeRef','synthetic-notice-r2'));
select throws_ok($$select public.privacy_command(pg_temp.pv_id(10),'write',pg_temp.pv_record(31))$$,'22023',null,'Clinic requires health-reviewed retention');
select public.privacy_command(pg_temp.pv_id(10),'retention','{"purpose":"example_care","days":30,"healthReviewed":true,"reviewRef":"synthetic-medical-review"}');
select lives_ok($$select public.privacy_command(pg_temp.pv_id(10),'write',pg_temp.pv_record(31))$$,'reviewed health storage works');
select public.set_business_type(pg_temp.pv_id(10),'hospital','clinic',false);
select ok((public.privacy_command(pg_temp.pv_id(10),'profile')->'requirements') ? 'interop_review','saved Hospital type drives shared requirements');
select public.privacy_command(pg_temp.pv_id(10),'consent',jsonb_build_object('subjectId',pg_temp.pv_id(20),'purpose','example_care','granted',false,'explicit',true,'noticeRef','synthetic-withdrawal'));
select throws_ok($$select public.privacy_command(pg_temp.pv_id(10),'read',jsonb_build_object('id',pg_temp.pv_id(31)))$$,'42501',null,'withdrawal immediately blocks consent-based reads');
select throws_ok($$select public.privacy_command(pg_temp.pv_id(10),'write',pg_temp.pv_record(32))$$,'42501',null,'withdrawal blocks new storage');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.pv_id(10) and entity='privacy_consent' and meta->>'granted'='false' and meta->>'previousGranted'='true'),'withdrawal history is retained without the payload');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.pv_id(10) and entity='privacy_consent' and meta->>'noticeRef'='synthetic-notice-r2' and meta->>'explicit'='true'),'explicit consent keeps its notice-version evidence');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.pv_id(10) and entity='privacy_retention' and meta->>'reviewRef'='synthetic-medical-review' and meta->>'days'='30'),'retention approval evidence survives policy changes');
select public.privacy_command(pg_temp.pv_id(10),'consent',jsonb_build_object('subjectId',pg_temp.pv_id(20),'purpose','example_care','granted',true,'explicit',true,'noticeRef','synthetic-notice-r3'));
select public.privacy_command(pg_temp.pv_id(10),'hold',jsonb_build_object('id',pg_temp.pv_id(31),'held',true,'reviewRef','synthetic-hold'));
reset role;
update public.privacy_vault set erase_after=now()-interval '1 day' where org_id=pg_temp.pv_id(10);
set local role authenticated;
select is(public.privacy_command(pg_temp.pv_id(10),'erase')->>'erased','1','erasure removes due unheld payloads');
select is(public.privacy_command(pg_temp.pv_id(10),'erase')->>'erased','0','erasure retry is idempotent');
select throws_ok($$select public.privacy_command(pg_temp.pv_id(10),'read',jsonb_build_object('id',pg_temp.pv_id(31)))$$,'42501',null,'hold preserves data without permitting expired processing');
select public.privacy_command(pg_temp.pv_id(10),'hold',jsonb_build_object('id',pg_temp.pv_id(31),'held',false,'reviewRef','synthetic-release'));
reset role;
select is((select count(*) from public.privacy_vault where org_id=pg_temp.pv_id(10)),1::bigint,'held record survived the first erasure');
set local role service_role;
select set_config('request.jwt.claims','{"role":"service_role"}',true);
select throws_ok($$select * from public.privacy_vault$$,'42501',null,'service capability cannot bypass audited reads');
select is(public.purge_privacy_vault(100),1,'scheduled worker erases released due payload');
select is(public.purge_privacy_vault(100),0,'scheduled worker retry is idempotent');
reset role;
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pv_id(1),'role','authenticated','aal','aal2')::text,true);
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pv_id(4),'role','authenticated','aal','aal2')::text,true);
select public.privacy_command(pg_temp.pv_id(11),'processor','{"processorRef":"example-shop-processor","purpose":"example_care","legalBasisRef":"synthetic-other-basis","agreementRef":"synthetic-other-agreement","dataClasses":["personal"]}');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pv_id(1),'role','authenticated','aal','aal2')::text,true);
select public.privacy_command(pg_temp.pv_id(10),'processor','{"processorRef":"example-lab","purpose":"example_care","legalBasisRef":"synthetic-basis-review","agreementRef":"synthetic-agreement-r1","dataClasses":["health"]}');
select is(jsonb_array_length(public.privacy_command(pg_temp.pv_id(10),'export_processors')),1,'processor metadata exports for ROPA integration');
select is(public.privacy_command(pg_temp.pv_id(10),'export_processors')->0->>'legal_basis_ref','synthetic-basis-review','export records the declared basis reference');
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary) values(pg_temp.pv_id(10),auth.uid(),'privacy_vault','read','Forged')$$,'42501',null,'privacy audit events cannot be forged');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pv_id(3),'role','authenticated','aal','aal2')::text,true);
select throws_ok($$select public.privacy_command(pg_temp.pv_id(10),'profile')$$,'42501',null,'member denied');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pv_id(5),'role','authenticated','aal','aal2')::text,true);
select throws_ok($$select public.privacy_command(pg_temp.pv_id(10),'profile')$$,'42501',null,'accountant denied');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pv_id(2),'role','authenticated','aal','aal2')::text,true);
select lives_ok($$select public.privacy_command(pg_temp.pv_id(10),'profile')$$,'admin allowed');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pv_id(1),'role','authenticated')::text,true);
select throws_ok($$select public.privacy_command(pg_temp.pv_id(10),'profile')$$,'42501',null,'unknown session assurance denied');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pv_id(1),'role','authenticated','aal','aal2')::text,true);
select public.privacy_command(pg_temp.pv_id(10),'write',pg_temp.pv_record(32));
reset role;
create function pg_temp.reject_privacy_audit() returns trigger language plpgsql as $$begin raise exception 'Synthetic privacy audit failure'; end$$;
create trigger synthetic_privacy_audit_failure before insert on public.audit_log for each row execute function pg_temp.reject_privacy_audit();
set local role authenticated;
select throws_ok($$select public.privacy_command(pg_temp.pv_id(10),'read',jsonb_build_object('id',pg_temp.pv_id(32)))$$,'P0001','Synthetic privacy audit failure','failed audit blocks the read result');
select throws_ok($$select public.privacy_command(pg_temp.pv_id(10),'consent',jsonb_build_object('subjectId',pg_temp.pv_id(20),'purpose','example_care','granted',false,'explicit',true,'noticeRef','synthetic-withdrawal'))$$,'P0001','Synthetic privacy audit failure','failed audit rolls back withdrawal');
reset role;
select ok((select granted from public.privacy_consents where org_id=pg_temp.pv_id(10) and subject_id=pg_temp.pv_id(20)),'consent unchanged on audit failure');
update public.privacy_vault set erase_after=now()-interval '1 day' where org_id=pg_temp.pv_id(10);
set local role authenticated;
select throws_ok($$select public.privacy_command(pg_temp.pv_id(10),'erase')$$,'P0001','Synthetic privacy audit failure','failed audit rolls back erasure');
reset role;
select is((select count(*) from public.privacy_vault where org_id=pg_temp.pv_id(10)),1::bigint,'payload retained on audit failure');
select * from finish();
rollback;
