-- Synthetic records only. Every change rolls back.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.cc(n int) returns uuid language sql immutable as $$
  select ('bc330000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.cc_as(n int) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.cc(n),'role','authenticated','aal','aal2')::text,true);
end;
$$;
create function pg_temp.cc_sale(n int,transferable boolean default true,patient int default 20,price bigint default 100,sessions int default 3) returns jsonb language sql as $$
  select public.clinic_course_command(pg_temp.cc(10),pg_temp.cc(patient),'sell',jsonb_build_object('id',pg_temp.cc(n),
    'name','Synthetic package','sessions',sessions,'totalSatang',price,'expiresOn',(now() at time zone 'Asia/Bangkok')::date+30,
    'transferable',transferable,'paymentAccount','1110'));
$$;
create function pg_temp.cc_cmd(cmd text,n int,data jsonb default '{}',patient int default 20) returns jsonb language sql as $$
  select public.clinic_course_command(pg_temp.cc(10),pg_temp.cc(patient),cmd,jsonb_build_object('id',pg_temp.cc(n))||data);
$$;
create function pg_temp.cc_query(cmd text,n int,data jsonb default '{}',patient int default 20) returns text language sql as $$
  select format('select pg_temp.cc_cmd(%L,%L,%L,%L)',cmd,n,data,patient);
$$;

insert into auth.users(id) select pg_temp.cc(n) from generate_series(1,5) n;
insert into public.organizations(id,name,slug) values(pg_temp.cc(10),'Synthetic Course Clinic','synthetic-courses'),(pg_temp.cc(11),'Synthetic Other Clinic','synthetic-other-courses');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.cc(10),pg_temp.cc(1),'owner'),(pg_temp.cc(10),pg_temp.cc(2),'member'),
  (pg_temp.cc(10),pg_temp.cc(3),'accountant'),(pg_temp.cc(11),pg_temp.cc(4),'member'),(pg_temp.cc(10),pg_temp.cc(5),'member');
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.cc(10),pg_temp.cc(1),'clinic_staff'),(pg_temp.cc(10),pg_temp.cc(2),'clinic_staff'),(pg_temp.cc(11),pg_temp.cc(4),'practitioner');
insert into public.org_settings(org_id,business_type) values(pg_temp.cc(10),'clinic'),(pg_temp.cc(11),'clinic')
  on conflict(org_id) do update set business_type=excluded.business_type;
insert into public.privacy_retention(org_id,purpose,days,health_reviewed,review_ref,approved_by)
  values(pg_temp.cc(10),'clinic_care',365,true,'synthetic-policy',pg_temp.cc(1));
select pg_temp.cc_as(1);
set local role authenticated;
select public.install_thai_sme_chart(pg_temp.cc(10));
do $$begin
  for n in 20..22 loop
    perform public.clinic_patient_command(pg_temp.cc(10),'create',jsonb_build_object('id',pg_temp.cc(n),'explicitConsent',true,
      'noticeRef','synthetic-notice','profileCiphertext','p1.1.'||repeat('A',16)||'.'||repeat('A',22)||'.'||repeat('A',24)));
  end loop;
end$$;
reset role;

select ok(not has_table_privilege('authenticated','public.clinic_course_packages','select'),'course reads require audited command');
select ok(not has_table_privilege('authenticated','public.clinic_course_events','insert'),'no direct session insert');
select ok(not has_table_privilege('service_role','public.clinic_course_packages','select'),'service role cannot reveal courses');
select ok(not has_function_privilege('anon','public.clinic_course_command(uuid,uuid,text,jsonb)','execute'),'anonymous commands denied');
select ok(not has_function_privilege('service_role','public.clinic_course_command(uuid,uuid,text,jsonb)','execute'),'service commands denied');
select is((select count(*) from pg_catalog.pg_attribute a join pg_catalog.pg_class c on c.oid=a.attrelid
  left join public.privacy_classification p on p.table_name=c.relname and p.column_name=a.attname
  where c.relname in ('clinic_course_packages','clinic_course_events') and a.attnum>0 and not a.attisdropped and p.table_name is null),0::bigint,'all course columns classified');

set local role authenticated;
select pg_temp.cc_as(2);
select is((pg_temp.cc_sale(30)->>'canPost')::boolean,false,'clinic staff sell without gaining finance posting');
select lives_ok('select pg_temp.cc_sale(30)','identical sale retry is safe');
select throws_ok('select pg_temp.cc_sale(30,true,20,101)','23505',null,'changed sale replay rejected');
select throws_ok('select pg_temp.cc_sale(31,true,20,2,3)','23514',null,'price must allocate a positive satang per session');
select lives_ok(pg_temp.cc_query('consume',30,jsonb_build_object('requestId',pg_temp.cc(40))),'first check-in consumes one session');
select lives_ok(pg_temp.cc_query('consume',30,jsonb_build_object('requestId',pg_temp.cc(40))),'retried check-in does not consume twice');
select is((pg_temp.cc_cmd('list',30)->'courses'->0->>'used')::int,1,'one session consumed');
select is((pg_temp.cc_cmd('list',30)->'courses'->0->>'recognizedSatang')::bigint,33::bigint,'first third rounds down');
select throws_ok(pg_temp.cc_query('transfer',30,jsonb_build_object('recipientId',pg_temp.cc(21))),'23514',null,'used course cannot transfer');
select lives_ok(pg_temp.cc_query('consume',30,jsonb_build_object('requestId',pg_temp.cc(41))),'second session');
select lives_ok(pg_temp.cc_query('consume',30,jsonb_build_object('requestId',pg_temp.cc(42))),'third session takes rounding remainder');
select throws_ok(pg_temp.cc_query('consume',30,jsonb_build_object('requestId',pg_temp.cc(43))),'23514',null,'sessions never go negative');
select is((pg_temp.cc_cmd('list',30)->'courses'->0->>'recognizedSatang')::bigint,100::bigint,'all satang recognized exactly');
select throws_ok(pg_temp.cc_query('post',30,jsonb_build_object('eventId',pg_temp.cc(30))),'42501',null,'clinic-only role cannot post journals');

select pg_temp.cc_as(1);
select throws_ok(pg_temp.cc_query('post',30,jsonb_build_object('eventId',pg_temp.cc(30))),'P0001','Post a journal only into a closed period.','posting preserves closed-period policy');
select public.update_finance_lock_date(pg_temp.cc(10),(now() at time zone 'Asia/Bangkok')::date);
select throws_ok(pg_temp.cc_query('post',30,jsonb_build_object('eventId',pg_temp.cc(40))),'22023',null,'sale deferral must post before recognition');
select lives_ok(pg_temp.cc_query('post',30,jsonb_build_object('eventId',pg_temp.cc(30))),'cash payment posts to deferred liability');
select lives_ok(pg_temp.cc_query('post',30,jsonb_build_object('eventId',pg_temp.cc(30))),'posting retry has no duplicate journal');
select lives_ok(pg_temp.cc_query('post',30,jsonb_build_object('eventId',pg_temp.cc(40))),'first session posts recognition');
select lives_ok(pg_temp.cc_query('post',30,jsonb_build_object('eventId',pg_temp.cc(41))),'second session posts recognition');
select lives_ok(pg_temp.cc_query('post',30,jsonb_build_object('eventId',pg_temp.cc(42))),'last session posts remainder');
reset role;
select is((select count(*) from public.journal_entries where org_id=pg_temp.cc(10)),4::bigint,'one sale and three session journals');
select is((select debit_satang from public.journal_lines l join public.clinic_course_events e on e.org_id=l.org_id and e.entry_id=l.entry_id where e.id=pg_temp.cc(30) and l.account_code='1110'),100::bigint,'sale debits cash');
select is((select credit_satang from public.journal_lines l join public.clinic_course_events e on e.org_id=l.org_id and e.entry_id=l.entry_id where e.id=pg_temp.cc(30) and l.account_code='2120'),100::bigint,'sale credits deferred revenue');
select is((select sum(credit_satang)::bigint from public.journal_lines where org_id=pg_temp.cc(10) and account_code='4100'),100::bigint,'sessions credit revenue exactly once');
select is((select sum(credit_satang-debit_satang)::bigint from public.journal_lines where org_id=pg_temp.cc(10) and account_code='2120'),0::bigint,'all sessions clear deferred revenue');
select is((select amount_satang from public.clinic_course_events where org_id=pg_temp.cc(10) and id=pg_temp.cc(42)),34::bigint,'final session gets remaining satang');
select ok(not exists(select 1 from public.journal_entries where org_id=pg_temp.cc(10) and (memo like '%Synthetic%' or memo like '%bc330%')),'journal memos have no patient or package identifiers');

set local role authenticated;
select pg_temp.cc_as(2);
select lives_ok('select pg_temp.cc_sale(31)','unused transferable course');
select lives_ok(pg_temp.cc_query('transfer',31,jsonb_build_object('recipientId',pg_temp.cc(21))),'transfer to consenting same-tenant patient');
select throws_ok(pg_temp.cc_query('consume',31,jsonb_build_object('requestId',pg_temp.cc(50))),'P0002',null,'former patient cannot use transferred course');
select is(jsonb_array_length(pg_temp.cc_cmd('list',31,'{}',21)->'courses'),1,'recipient sees transferred balance');
reset role;
select is((select expires_on from public.clinic_course_packages where org_id=pg_temp.cc(10) and id=pg_temp.cc(31)),(now() at time zone 'Asia/Bangkok')::date+30,'transfer keeps original expiry');
select is((select count(*) from public.journal_entries where org_id=pg_temp.cc(10)),4::bigint,'transfer creates no revenue journal');
set local role authenticated;
select lives_ok('select pg_temp.cc_sale(32,false)','nontransferable course');
select throws_ok(pg_temp.cc_query('transfer',32,jsonb_build_object('recipientId',pg_temp.cc(21))),'23514',null,'sale transfer rule is enforced');
select throws_ok(pg_temp.cc_query('consume',32,jsonb_build_object('requestId',pg_temp.cc(40))),'23505',null,'session request cannot be reused for another course');
select throws_ok(pg_temp.cc_query('transfer',31,jsonb_build_object('recipientId',pg_temp.cc(999)),21),'P0002',null,'recipient must exist within tenant');
select lives_ok('select pg_temp.cc_sale(33)','course for audit rollback check');
reset role;
create function pg_temp.cc_reject_audit() returns trigger language plpgsql as $$begin
  if new.entity='clinic_course' then raise exception 'Synthetic course audit failure'; end if;
  return new;
end$$;
create trigger synthetic_cc_audit before insert on public.audit_log for each row execute function pg_temp.cc_reject_audit();
set local role authenticated;
select throws_ok(pg_temp.cc_query('consume',33,jsonb_build_object('requestId',pg_temp.cc(53))),'P0001','Synthetic course audit failure','failed audit rolls session back');
reset role;
select is((select used from public.clinic_course_packages where org_id=pg_temp.cc(10) and id=pg_temp.cc(33)),0,'failed audit leaves balance intact');
select is((select count(*) from public.clinic_course_events where org_id=pg_temp.cc(10) and id=pg_temp.cc(53)),0::bigint,'failed audit leaves no session event');
drop trigger synthetic_cc_audit on public.audit_log;
update public.clinic_course_packages set expires_on=(now() at time zone 'Asia/Bangkok')::date-1 where org_id=pg_temp.cc(10) and id=pg_temp.cc(32);
set local role authenticated;
select throws_ok(pg_temp.cc_query('consume',32,jsonb_build_object('requestId',pg_temp.cc(51))),'23514',null,'expired course cannot be used');
reset role;
update public.clinic_course_packages set expires_on=(now() at time zone 'Asia/Bangkok')::date-1 where org_id=pg_temp.cc(10) and id=pg_temp.cc(31);
set local role authenticated;
select throws_ok(pg_temp.cc_query('transfer',31,jsonb_build_object('recipientId',pg_temp.cc(22)),21),'23514',null,'expired transferable course cannot move');
select pg_temp.cc_as(3);
select throws_ok(pg_temp.cc_query('list',30),'42501',null,'finance-only user cannot read patient courses');
select pg_temp.cc_as(4);
select throws_ok(pg_temp.cc_query('list',30),'42501',null,'foreign clinical member denied');
select pg_temp.cc_as(5);
select throws_ok(pg_temp.cc_query('list',30),'42501',null,'ordinary member denied');
select pg_temp.cc_as(2);
reset role;
update public.org_settings set business_type='general' where org_id=pg_temp.cc(10);
set local role authenticated;
select throws_ok(pg_temp.cc_query('list',30),'42501',null,'disabled clinic profile blocks courses');
reset role;
update public.org_settings set business_type='clinic' where org_id=pg_temp.cc(10);
update public.privacy_retention set health_reviewed=false where org_id=pg_temp.cc(10) and purpose='clinic_care';
set local role authenticated;
select throws_ok(pg_temp.cc_query('list',30),'42501',null,'unreviewed retention blocks courses');
reset role;
update public.privacy_retention set health_reviewed=true where org_id=pg_temp.cc(10) and purpose='clinic_care';
update public.privacy_consents set granted=false where org_id=pg_temp.cc(10) and subject_id=pg_temp.cc(20);
set local role authenticated;
select throws_ok(pg_temp.cc_query('list',30),'P0002',null,'withdrawn consent blocks course read');
select throws_ok(pg_temp.cc_query('consume',32,jsonb_build_object('requestId',pg_temp.cc(52))),'P0002',null,'withdrawn consent blocks session writes');
reset role;
select is((select recognized_satang from public.clinic_course_packages where org_id=pg_temp.cc(10) and id=pg_temp.cc(32)),0::bigint,'expiry does not recognize unused value');
set constraints all immediate;
select * from finish();
rollback;
