begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.br_id(n int) returns uuid language sql immutable as $$
  select ('bd255000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.br_snapshot(p jsonb default '{}') returns jsonb language sql as $$
  select '{"awareAt":"2020-01-01T00:00:00Z","reportedBy":"Synthetic reporter","type":"confidentiality",
    "description":"Synthetic export disclosed to an unintended recipient","dataCategories":"Synthetic names",
    "subjectCount":120,"recordCount":120,"sensitiveData":false,"risk":"unassessed","riskReason":"",
    "pdpcDecision":"pending","pdpcSentAt":null,"pdpcChannel":"","pdpcReference":"","pdpcSummary":"",
    "pdpcLateReason":"","subjectNoticeRequired":false,"subjectSentAt":null,"subjectMethod":"",
    "subjectNoticeCount":null,"containment":"","remediation":"","eventIds":[],"status":"investigating","closedAt":null}'::jsonb || p;
$$;
create function pg_temp.br_save(n int, rev int, p jsonb default '{}') returns jsonb language sql as $$
  select public.breach_incident_command(pg_temp.br_id(10),'save',jsonb_build_object('id',pg_temp.br_id(n),'expectedRevision',rev,'incident',pg_temp.br_snapshot(p)));
$$;
insert into auth.users(id) select pg_temp.br_id(n) from generate_series(1,5) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.br_id(10),'Synthetic Workspace A','synthetic-breach-a'),
  (pg_temp.br_id(11),'Synthetic Workspace B','synthetic-breach-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.br_id(10),pg_temp.br_id(1),'owner'),(pg_temp.br_id(10),pg_temp.br_id(2),'admin'),
  (pg_temp.br_id(10),pg_temp.br_id(3),'member'),(pg_temp.br_id(11),pg_temp.br_id(4),'owner'),
  (pg_temp.br_id(10),pg_temp.br_id(5),'accountant');
insert into public.security_events(org_id,id,event,outcome,source,created_at) values
  (pg_temp.br_id(10),pg_temp.br_id(20),'break_glass_reviewed','reviewed','break_glass',now() - interval '800 days'),
  (pg_temp.br_id(11),pg_temp.br_id(21),'break_glass_reviewed','reviewed','break_glass',now() - interval '800 days'),
  (pg_temp.br_id(10),pg_temp.br_id(22),'break_glass_reviewed','reviewed','break_glass',now() - interval '800 days');
select is((select count(*) from pg_class where relname in ('breach_incident_revisions','breach_incident_events') and relrowsecurity and relforcerowsecurity),2::bigint,'RLS is enabled and forced');
select is((select count(*) from public.privacy_classification where table_name in ('breach_incident_revisions','breach_incident_events')),10::bigint,'all new columns have privacy classifications');
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.br_id(1),'role','authenticated','aal','aal1')::text,true);
select is(pg_temp.br_save(30,0)->>'revision','1','owner creates an initial revision');
select is(pg_temp.br_save(37,0,'{"awareAt":"2020-01-01T07:00:00+07:00","risk":"no_risk","riskReason":"Synthetic assessment","pdpcDecision":"not_required"}')->'incident'->>'awareAt','2020-01-01T00:00:00.000000Z','offset timestamps are stored in UTC');
select is(pg_temp.br_save(30,1,'{"containment":"Synthetic containment"}')->>'revision','2','save appends a new revision');
select is((select count(*) from public.breach_incident_revisions where incident_id=pg_temp.br_id(30)),2::bigint,'prior revisions remain');
select is(public.breach_incident_command(pg_temp.br_id(10),'history',jsonb_build_object('id',pg_temp.br_id(30)))->1->'incident'->>'containment','','initial snapshot remains unchanged');
select throws_ok($$select pg_temp.br_save(30,1)$$,'40001',null,'stale editor cannot overwrite newer evidence');
select throws_ok($$select pg_temp.br_save(31,0,'{"risk":"no_risk"}')$$,'22023',null,'no-risk decision requires reasoning');
select throws_ok($$select pg_temp.br_save(31,0,'{"risk":"risk"}')$$,'22023',null,'risk assessment requires reasoning');
select throws_ok($$select pg_temp.br_save(31,0,'{"risk":"no_risk","riskReason":"\t\n"}')$$,'22023',null,'whitespace-only assessment reason is rejected');
select throws_ok($$select pg_temp.br_save(31,0,'{"pdpcDecision":"not_required"}')$$,'22023',null,'not-required decision needs a no-risk assessment');
select is(pg_temp.br_save(31,0,'{"risk":"no_risk","riskReason":"Synthetic assessment","pdpcDecision":"not_required"}')->>'revision','1','documented no-risk decision is recorded');
select throws_ok($$select pg_temp.br_save(32,0,'{"pdpcDecision":"required","pdpcSentAt":"2020-01-04T00:00:00Z"}')$$,'22023',null,'notice requires channel, reference and summary');
select lives_ok($$select pg_temp.br_save(32,0,'{"pdpcDecision":"required","pdpcSentAt":"2020-01-04T00:00:00Z","pdpcChannel":"Synthetic channel","pdpcReference":"SYNTHETIC-1","pdpcSummary":"Synthetic summary"}')$$,'exactly 72 hours does not require a late reason');
select throws_ok($$select pg_temp.br_save(33,0,'{"pdpcDecision":"required","pdpcSentAt":"2020-01-04T00:00:01Z","pdpcChannel":"Synthetic channel","pdpcReference":"SYNTHETIC-2","pdpcSummary":"Synthetic summary"}')$$,'22023',null,'late notice requires a reason');
select throws_ok($$select pg_temp.br_save(33,0,'{"pdpcDecision":"required","pdpcSentAt":"2020-01-04T00:00:01Z","pdpcChannel":"Synthetic channel","pdpcReference":"SYNTHETIC-2","pdpcSummary":"Synthetic summary","pdpcLateReason":"\t\n"}')$$,'22023',null,'whitespace-only late reason is rejected');
select lives_ok($$select pg_temp.br_save(33,0,'{"pdpcDecision":"required","pdpcSentAt":"2020-01-04T00:00:01Z","pdpcChannel":"Synthetic channel","pdpcReference":"SYNTHETIC-2","pdpcSummary":"Synthetic summary","pdpcLateReason":"Synthetic delay"}')$$,'late notice with reason is retained');
select throws_ok($$select pg_temp.br_save(34,0,'{"risk":"high_risk","riskReason":"Synthetic assessment","status":"closed","closedAt":"2020-01-05T00:00:00Z"}')$$,'22023',null,'high-risk closure requires notices');
select lives_ok($$select pg_temp.br_save(34,0,'{"risk":"high_risk","riskReason":"Synthetic assessment","status":"closed","closedAt":"2020-01-05T00:00:00Z","pdpcDecision":"required","pdpcSentAt":"2020-01-02T00:00:00Z","pdpcChannel":"Synthetic channel","pdpcReference":"SYNTHETIC-3","pdpcSummary":"Synthetic summary","subjectNoticeRequired":true,"subjectSentAt":"2020-01-03T00:00:00Z","subjectMethod":"Synthetic method","subjectNoticeCount":120}')$$,'high-risk closure accepts complete notification evidence');
select throws_ok($$select pg_temp.br_save(35,0,'{"subjectSentAt":"2020-01-03T00:00:00Z","subjectNoticeRequired":true}')$$,'22023',null,'subject notice needs method and count');
select throws_ok($$select pg_temp.br_save(35,0,'{"pdpcSentAt":"2019-12-31T23:00:00Z"}')$$,'22023',null,'notice cannot precede awareness');
select throws_ok($$select pg_temp.br_save(35,0,'{"closedAt":"2020-01-05T00:00:00Z"}')$$,'22023',null,'closure time requires closed status');
select throws_ok($$select pg_temp.br_save(35,0,jsonb_build_object('awareAt',clock_timestamp()+interval '1 day'))$$,'22023',null,'future awareness is rejected');
select throws_ok($$select pg_temp.br_save(35,0,'{"subjectCount":-1}')$$,'22023',null,'negative affected count is rejected');
select throws_ok($$select pg_temp.br_save(35,0,'{"recordCount":1.5}')$$,'22023',null,'fractional affected count is rejected');
select throws_ok($$select pg_temp.br_save(35,0,'{"sensitiveData":"false"}')$$,'22023',null,'string booleans are rejected');
select throws_ok($$select pg_temp.br_save(35,0,'{"description":null}')$$,'22023',null,'null description is rejected');
select throws_ok($$select pg_temp.br_save(35,0,'{"awareAt":"infinity"}')$$,'22023',null,'infinite timestamp is rejected');
select throws_ok($$select pg_temp.br_save(35,0,'{"awareAt":"2020-99-99T00:00:00Z"}')$$,'22023',null,'invalid calendar timestamp is rejected');
select throws_ok($$select pg_temp.br_save(35,0,'{"unexpected":true}')$$,'22023',null,'unknown snapshot fields are rejected');
select throws_ok($$select public.breach_incident_command(pg_temp.br_id(10),'save','{"id":"invalid","expectedRevision":0,"incident":{}}')$$,'22023',null,'malformed command is rejected');
select throws_ok($$select public.breach_incident_command(pg_temp.br_id(10),'list','{"offset":null}')$$,'22023',null,'null offset is rejected');
select throws_ok($$select public.breach_incident_command(pg_temp.br_id(10),'list','{"orgId":"override"}')$$,'22023',null,'query cannot override tenant');
select lives_ok($$select pg_temp.br_save(35,0,jsonb_build_object('eventIds',jsonb_build_array(pg_temp.br_id(20))))$$,'same-workspace event is linked');
select throws_ok($$select pg_temp.br_save(36,0,jsonb_build_object('eventIds',jsonb_build_array(pg_temp.br_id(21))))$$,'22023',null,'cross-workspace event is rejected');
select throws_ok($$select pg_temp.br_save(36,0,jsonb_build_object('eventIds',jsonb_build_array(pg_temp.br_id(20),pg_temp.br_id(20))))$$,'22023',null,'duplicate events are rejected');
select is((select count(*) from public.breach_incident_events),1::bigint,'linked event has a revision-specific FK row');
select is(jsonb_array_length(public.breach_incident_command(pg_temp.br_id(10),'export',jsonb_build_object('id',pg_temp.br_id(30)))) ,2,'export includes all revisions');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.br_id(10) and entity='breach_incident' and action='read'),'export is audited');
select is(public.breach_incident_command(pg_temp.br_id(10),'list')->>'total','7','register lists latest records only');
select is(jsonb_array_length(public.breach_incident_command(pg_temp.br_id(10),'dashboard')),2,'dashboard excludes notified and not-required decisions');
select throws_ok($$update public.breach_incident_revisions set revision=99$$,'42501',null,'authenticated direct update is denied');
select throws_ok($$delete from public.breach_incident_events$$,'42501',null,'authenticated direct event-link deletion is denied');
select throws_ok($$insert into public.breach_incident_revisions(org_id,incident_id,revision,snapshot,recorded_by) values(pg_temp.br_id(10),pg_temp.br_id(40),1,pg_temp.br_snapshot(),pg_temp.br_id(1))$$,'42501',null,'authenticated direct insertion is denied');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.br_id(3),'role','authenticated','aal','aal1')::text,true);
select is((select count(*) from public.breach_incident_revisions),0::bigint,'member cannot read revisions through RLS');
select throws_ok($$select public.breach_incident_command(pg_temp.br_id(10),'list')$$,'42501',null,'member cannot use RPC');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.br_id(5),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.breach_incident_command(pg_temp.br_id(10),'list')$$,'42501',null,'accountant cannot use RPC');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.br_id(4),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.breach_incident_command(pg_temp.br_id(10),'list')$$,'42501',null,'other-workspace owner cannot list');
select is((select count(*) from public.breach_incident_revisions),0::bigint,'other-workspace owner sees no revisions');
select throws_ok($$select public.breach_incident_command(pg_temp.br_id(11),'history',jsonb_build_object('id',pg_temp.br_id(30)))$$,'P0002',null,'cross-workspace history unavailable');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.br_id(2),'role','authenticated','aal','aal1')::text,true);
select lives_ok($$select public.breach_incident_command(pg_temp.br_id(10),'list')$$,'admin can list');
select lives_ok($$select public.breach_incident_command(pg_temp.br_id(10),'save',jsonb_build_object('id','11111111-1111-1111-1111-111111111111','expectedRevision',0,'incident',pg_temp.br_snapshot()))$$,'canonical PostgreSQL UUID IDs do not require an RFC variant');
select is(public.breach_incident_command(pg_temp.br_id(10),'history','{"id":"11111111-1111-1111-1111-111111111111"}')->0->>'id','11111111-1111-1111-1111-111111111111','direct RPC incident remains readable');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.br_id(1),'role','authenticated')::text,true);
select throws_ok($$select public.breach_incident_command(pg_temp.br_id(10),'list')$$,'42501',null,'missing session assurance is rejected');
reset role;
select throws_ok($$update public.breach_incident_revisions set revision=99$$,'42501',null,'even privileged update cannot rewrite history');
select throws_ok($$delete from public.breach_incident_events$$,'42501',null,'even privileged event-link deletion is blocked');
set local role service_role;
select throws_ok($$select public.breach_incident_command(pg_temp.br_id(10),'list')$$,'42501',null,'service role cannot bypass user context');
select throws_ok($$select * from public.breach_incident_revisions$$,'42501',null,'service role cannot bypass reads');
reset role;
select is(public.purge_security_events(730),2::bigint,'retention purges expired events without incident links');
select is((select count(*) from public.security_events where id=pg_temp.br_id(20)),1::bigint,'retention preserves linked incident evidence');
select is((select count(*) from public.security_events where id=pg_temp.br_id(22)),0::bigint,'linked evidence does not block unrelated event retention');
select * from finish();
rollback;
