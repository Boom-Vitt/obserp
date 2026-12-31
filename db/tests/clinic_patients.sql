begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.cp_id(n int) returns uuid language sql immutable as $$
  select ('bc328000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.cp_create(n int, health boolean default false) returns jsonb language sql as $$
  select jsonb_build_object('id',pg_temp.cp_id(n),'explicitConsent',true,'noticeRef','synthetic-notice',
    'profileCiphertext','p1.1.'||repeat('A',16)||'.'||repeat('A',22)||'.'||repeat('A',24))
    ||case when health then jsonb_build_object('healthCiphertext','p1.1.'||repeat('B',16)||'.'||repeat('B',22)||'.'||repeat('B',24)) else '{}'::jsonb end;
$$;
insert into auth.users(id) select pg_temp.cp_id(n) from generate_series(1,11) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.cp_id(100),'Synthetic Clinic','synthetic-registry'),(pg_temp.cp_id(101),'Synthetic Foreign Clinic','synthetic-foreign-registry');
insert into public.memberships(org_id,user_id,role)
  select pg_temp.cp_id(100),pg_temp.cp_id(n),case n when 1 then 'owner'::public.role_enum when 2 then 'admin'::public.role_enum when 3 then 'accountant'::public.role_enum else 'member'::public.role_enum end
  from generate_series(1,10) n;
insert into public.memberships(org_id,user_id,role) values (pg_temp.cp_id(101),pg_temp.cp_id(11),'member');
delete from public.user_roles where org_id=pg_temp.cp_id(100) and user_id in (select pg_temp.cp_id(n) from generate_series(4,9) n);
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.cp_id(100),pg_temp.cp_id(4),'sales'),(pg_temp.cp_id(100),pg_temp.cp_id(5),'telesale'),
  (pg_temp.cp_id(100),pg_temp.cp_id(6),'warehouse'),(pg_temp.cp_id(100),pg_temp.cp_id(7),'hr'),
  (pg_temp.cp_id(100),pg_temp.cp_id(8),'clinic_staff'),(pg_temp.cp_id(100),pg_temp.cp_id(9),'practitioner'),
  (pg_temp.cp_id(101),pg_temp.cp_id(11),'practitioner');
insert into public.org_settings(org_id,business_type) values (pg_temp.cp_id(100),'clinic'),(pg_temp.cp_id(101),'hospital')
  on conflict(org_id) do update set business_type=excluded.business_type;
insert into public.privacy_retention(org_id,purpose,days,health_reviewed,review_ref,approved_by)
  values(pg_temp.cp_id(100),'clinic_care',365,true,'synthetic-policy',pg_temp.cp_id(1));

select ok(not has_table_privilege('authenticated','public.clinic_patients','select'),'no unaudited table read');
select ok(not has_table_privilege('service_role','public.clinic_patients','select'),'service role has no patient table grant');
select ok(not has_function_privilege('anon','public.clinic_patient_command(uuid,text,jsonb)','execute'),'anonymous command denied');
select ok(not has_function_privilege('service_role','public.clinic_patient_command(uuid,text,jsonb)','execute'),'service command denied');

set local role authenticated;
do $$ declare n int; begin
  for n in 1..10 loop
    perform set_config('request.jwt.claims',json_build_object('sub',pg_temp.cp_id(n),'role','authenticated','aal','aal1')::text,true);
    if n in (8,9) then
      perform public.clinic_patient_command(pg_temp.cp_id(100),'access');
    else
      begin
        perform public.clinic_patient_command(pg_temp.cp_id(100),'access');
        raise exception 'Nonclinical role unexpectedly allowed: %',n;
      exception when insufficient_privilege then null; end;
    end if;
  end loop;
end $$;
select pass('all ten built-in roles match the clinical access matrix');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.cp_id(11),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'list')$$,'42501',null,'foreign practitioner denied');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.cp_id(8),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'create',pg_temp.cp_create(200,true))$$,'42501',null,'clinic staff cannot write health fields');
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'create',pg_temp.cp_create(200)||'{"explicitConsent":false}'::jsonb)$$,'22023',null,'explicit consent required');
select is(public.clinic_patient_command(pg_temp.cp_id(100),'create',pg_temp.cp_create(200))->>'hn','1','first workspace HN');
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'create',pg_temp.cp_create(200))$$,'23505',null,'duplicate patient rejected atomically');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.cp_id(9),'role','authenticated','aal','aal1')::text,true);
select is(public.clinic_patient_command(pg_temp.cp_id(100),'create',pg_temp.cp_create(201,true))->>'hn','2','next HN is unique and sequential');
select is(public.clinic_patient_command(pg_temp.cp_id(100),'read',jsonb_build_object('id',pg_temp.cp_id(201)))->>'healthAccess','true','practitioner can read health');
select ok(public.clinic_patient_command(pg_temp.cp_id(100),'read',jsonb_build_object('id',pg_temp.cp_id(201)))->>'healthCiphertext' is not null,'practitioner receives health envelope');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.cp_id(8),'role','authenticated','aal','aal1')::text,true);
select is(public.clinic_patient_command(pg_temp.cp_id(100),'read',jsonb_build_object('id',pg_temp.cp_id(201)))->>'healthCiphertext',null,'clinic staff health ciphertext masked');
select is((public.clinic_patient_command(pg_temp.cp_id(100),'list')->0)-'id','{"hn":"1"}'::jsonb,'list contains only opaque id and HN');
select is(jsonb_array_length(public.clinic_patient_command(pg_temp.cp_id(100),'list','{"after":"1"}')),1,'keyset HN cursor');
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'read',jsonb_build_object('id',pg_temp.cp_id(999)))$$,'P0002',null,'unavailable patient is generic');
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary) values(pg_temp.cp_id(100),auth.uid(),'clinic_patient','read','Forged')$$,'42501',null,'clinic read events cannot be forged');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.cp_id(8),'role','authenticated')::text,true);
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'access')$$,'42501',null,'unknown session assurance denied');
reset role;
select is((select count(*) from public.audit_log where org_id=pg_temp.cp_id(100) and entity='clinic_patient' and action='read'),3::bigint,'every successful detail read has an audit row');
select is((select count(*) from public.audit_log where org_id=pg_temp.cp_id(100) and entity='clinic_patient' and action='list'),2::bigint,'every successful list has an audit row');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.cp_id(100) and entity='clinic_patient' and action='list'
  and meta->'patient_ids' @> jsonb_build_array(pg_temp.cp_id(201))),'list audit identifies the opaque patient ids returned');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.cp_id(100),pg_temp.cp_id(1),'practitioner');
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.cp_id(1),'role','authenticated','aal','aal1')::text,true);
select is(public.clinic_patient_command(pg_temp.cp_id(100),'access')->>'healthAccess','true','owner with an explicit practitioner role is allowed');
reset role;
delete from public.user_roles where org_id=pg_temp.cp_id(100) and user_id=pg_temp.cp_id(1) and role_key='practitioner';
set local role authenticated;
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'access')$$,'42501',null,'revoked clinical role immediately denies new commands');
reset role;
update public.privacy_consents set granted=false where org_id=pg_temp.cp_id(100) and subject_id=pg_temp.cp_id(201);
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.cp_id(8),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'read',jsonb_build_object('id',pg_temp.cp_id(201)))$$,'P0002',null,'withdrawal blocks detail');
select is(jsonb_array_length(public.clinic_patient_command(pg_temp.cp_id(100),'list')),1,'withdrawal removes HN from list');
reset role;
update public.clinic_patients set erase_after=now()-interval '1 day' where org_id=pg_temp.cp_id(100);
set local role authenticated;
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'read',jsonb_build_object('id',pg_temp.cp_id(200)))$$,'P0002',null,'expiry blocks detail');
select is(public.clinic_patient_command(pg_temp.cp_id(100),'list'),'[]'::jsonb,'expiry removes HNs');
reset role;
update public.clinic_patients set erase_after=now()+interval '1 year',created_at=now()-interval '2 days' where org_id=pg_temp.cp_id(100);
update public.privacy_retention set days=1 where org_id=pg_temp.cp_id(100);
set local role authenticated;
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'read',jsonb_build_object('id',pg_temp.cp_id(200)))$$,'P0002',null,'shortened current retention applies to old records');
reset role;
update public.privacy_retention set days=365,health_reviewed=false where org_id=pg_temp.cp_id(100);
set local role authenticated;
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'list')$$,'42501',null,'unreviewed policy denies reads');
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'create',pg_temp.cp_create(202))$$,'42501',null,'unreviewed policy denies writes');
reset role;
delete from public.privacy_retention where org_id=pg_temp.cp_id(100);
set local role authenticated;
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'list')$$,'42501',null,'missing policy denies reads');
reset role;
insert into public.privacy_retention(org_id,purpose,days,health_reviewed,review_ref,approved_by)
  values(pg_temp.cp_id(100),'clinic_care',365,true,'synthetic-policy',pg_temp.cp_id(1));
update public.org_settings set business_type='general' where org_id=pg_temp.cp_id(100);
set local role authenticated;
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'list')$$,'42501',null,'disabled profile denies reads');
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'create',pg_temp.cp_create(202))$$,'42501',null,'disabled profile denies writes');
reset role;
update public.org_settings set business_type='hospital' where org_id=pg_temp.cp_id(100);
set local role authenticated;
select lives_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'access')$$,'hospital profile enabled');
reset role;
create function pg_temp.reject_clinic_audit() returns trigger language plpgsql as $$begin raise exception 'Synthetic audit failure'; end$$;
create trigger synthetic_clinic_audit_failure before insert on public.audit_log for each row execute function pg_temp.reject_clinic_audit();
set local role authenticated;
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'read',jsonb_build_object('id',pg_temp.cp_id(200)))$$,'P0001','Synthetic audit failure','audit failure prevents detail result');
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'list')$$,'P0001','Synthetic audit failure','audit failure prevents HN list');
select throws_ok($$select public.clinic_patient_command(pg_temp.cp_id(100),'create',pg_temp.cp_create(202))$$,'P0001','Synthetic audit failure','audit failure prevents registration');
reset role;
select is((select count(*) from public.clinic_patients where org_id=pg_temp.cp_id(100)),2::bigint,'failed registration rolled back');
select is((select count(*) from public.privacy_consents where org_id=pg_temp.cp_id(100) and subject_id=pg_temp.cp_id(202)),0::bigint,'failed consent insertion rolled back');
drop trigger synthetic_clinic_audit_failure on public.audit_log;
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.cp_id(8),'role','authenticated','aal','aal1')::text,true);
do $$ begin
  for n in 300..350 loop perform public.clinic_patient_command(pg_temp.cp_id(100),'create',pg_temp.cp_create(n)); end loop;
end $$;
select is(jsonb_array_length(public.clinic_patient_command(pg_temp.cp_id(100),'list')),50,'patient list is bounded to fifty');
select is(jsonb_array_length(public.clinic_patient_command(pg_temp.cp_id(100),'list',jsonb_build_object('after',
  public.clinic_patient_command(pg_temp.cp_id(100),'list')->49->>'hn'))),2,'cursor returns remaining accessible patients without repeats');
reset role;
select * from finish();
rollback;
