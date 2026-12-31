begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.cid(n int) returns uuid language sql immutable as $$
  select ('c2530000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.consent_user(n int) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('sub',pg_temp.cid(n),'role','authenticated','aal','aal2')::text,true);
$$;
insert into auth.users(id) select pg_temp.cid(n) from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.cid(10),'Example Co., Ltd.','example-consent-a'),(pg_temp.cid(11),'Other Example Co., Ltd.','example-consent-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.cid(10),pg_temp.cid(1),'owner'),(pg_temp.cid(10),pg_temp.cid(2),'member'),
  (pg_temp.cid(10),pg_temp.cid(3),'member'),(pg_temp.cid(11),pg_temp.cid(4),'owner');
update public.user_roles set role_key='sales' where org_id=pg_temp.cid(10) and user_id=pg_temp.cid(2);
update public.user_roles set role_key='warehouse' where org_id=pg_temp.cid(10) and user_id=pg_temp.cid(3);
insert into public.clients(id,org_id,name) values(pg_temp.cid(30),pg_temp.cid(10),'Example customer');
insert into public.contacts(id,org_id,client_id,name,email,tags) values
  (pg_temp.cid(31),pg_temp.cid(10),pg_temp.cid(30),'Somchai Example','somchai@example.invalid',array['synthetic']);
insert into public.consent_purposes(org_id,id,key,name) values
  (pg_temp.cid(10),pg_temp.cid(20),'marketing','Example marketing'),
  (pg_temp.cid(11),pg_temp.cid(21),'marketing','Other marketing');
insert into public.consent_notice_versions(org_id,id,purpose_id,version,notice_text,created_by) values
  (pg_temp.cid(10),pg_temp.cid(40),pg_temp.cid(20),1,'Example notice version one',pg_temp.cid(1)),
  (pg_temp.cid(11),pg_temp.cid(41),pg_temp.cid(21),1,'Other workspace notice',pg_temp.cid(4));
insert into public.lead_forms(id,org_id,token,name,default_owner,consent_purpose_id) values
  (pg_temp.cid(50),pg_temp.cid(10),repeat('q',43),'Example enquiry',pg_temp.cid(1),pg_temp.cid(20));
insert into public.customer_segments(org_id,id,name,criteria,created_by)
  values(pg_temp.cid(10),pg_temp.cid(80),'Synthetic consent audience','{}',pg_temp.cid(1));

select ok(not has_table_privilege('authenticated','public.consent_events','insert,update,delete'),'ledger has no direct authenticated writes');
select ok(not has_function_privilege('anon','public.record_contact_consent(uuid,uuid,uuid,text,text,text,text)','execute'),'anonymous callers cannot record consent');
select ok(not has_function_privilege('authenticated','private.append_consent(uuid,uuid,uuid,text,text,text,text,uuid)','execute'),'private append cannot bypass the checked command');
select is((select count(*) from information_schema.columns c left join public.privacy_classification p using(table_name,column_name)
  where c.table_schema='public' and (c.table_name in ('consent_events','consent_notice_versions','consent_purposes')
    or (c.table_name='lead_forms' and c.column_name='consent_purpose_id')) and p.table_name is null),0::bigint,'all consent columns classified');

select pg_temp.consent_user(1);
set local role authenticated;
select throws_ok($$select public.record_customer_marketing_consent(pg_temp.cid(10),pg_temp.cid(31),true,true,'unversioned evidence')$$,'22023',null,'configured marketing purpose requires versioned evidence even for the first grant');
select lives_ok($$select public.record_contact_consent(pg_temp.cid(10),pg_temp.cid(31),pg_temp.cid(40),'granted','import','guardian','Synthetic guardian evidence')$$,'CRM staff records a versioned guardian grant');
select is((select event from public.consent_events where contact_id=pg_temp.cid(31)),'granted','grant saved');
select is((select actor_id from public.consent_events where contact_id=pg_temp.cid(31)),pg_temp.cid(1),'actor comes from verified session');
select is((public.customer_segment_preview(pg_temp.cid(10),'{}')->>'consented')::int,1,'marketing audience includes consented contact');
select is((select count(*) from public.consent_contacts(pg_temp.cid(10),pg_temp.cid(20))),1::bigint,'purpose filter includes active consent');
select set_config('test.consent_campaign',public.create_customer_broadcast(pg_temp.cid(10),pg_temp.cid(80),'Synthetic consent campaign','Synthetic campaign body','en')::text,true);
select set_config('test.consent_delivery',public.claim_customer_broadcast(pg_temp.cid(10),current_setting('test.consent_campaign')::uuid)->>'deliveryId',true);
select ok(nullif(current_setting('test.consent_delivery'),'') is not null,'an active versioned grant can be queued for broadcast without sending');
select lives_ok($$select public.publish_consent_notice(pg_temp.cid(10),'marketing','Example marketing','Example notice version two')$$,'editing notice publishes another version');
select is((select count(*) from public.consent_notice_versions where org_id=pg_temp.cid(10)),2::bigint,'both immutable notice versions retained');
select is(public.consent_history(pg_temp.cid(10),pg_temp.cid(31))->0->>'notice_text','Example notice version one','old evidence keeps original notice');
select throws_ok($$update public.consent_events set event='withdrawn'$$,'42501',null,'authenticated users cannot rewrite history');
select throws_ok($$delete from public.consent_events$$,'42501',null,'authenticated users cannot delete history');
select throws_ok($$select public.record_contact_consent(pg_temp.cid(10),pg_temp.cid(31),pg_temp.cid(41),'granted','manual','subject','Synthetic evidence')$$,'22023',null,'foreign notice cannot be applied');
select throws_ok($$select public.record_contact_consent(pg_temp.cid(10),pg_temp.cid(31),pg_temp.cid(40),'granted','manual','subject','')$$,'22023',null,'manual grant requires evidence reference');
select pg_temp.consent_user(2);
select throws_ok($$select public.record_contact_consent(pg_temp.cid(10),pg_temp.cid(31),pg_temp.cid(40),'granted','manual','subject','Synthetic forged grant')$$,'42501',null,'ordinary CRM staff cannot grant consent');
select lives_ok($$select public.record_contact_consent(pg_temp.cid(10),pg_temp.cid(31),pg_temp.cid(40),'withdrawn')$$,'withdrawal appends an event');
select is((select actor_id from public.consent_events where contact_id=pg_temp.cid(31) order by sequence desc limit 1),pg_temp.cid(2),'withdrawal records the CRM member actor');
select is((select count(*) from public.consent_events where contact_id=pg_temp.cid(31)),2::bigint,'withdrawal leaves grant intact');
select is((select event from public.consent_events where contact_id=pg_temp.cid(31) order by sequence desc limit 1),'withdrawn','latest status is withdrawn');
select is((select count(*) from public.consent_contacts(pg_temp.cid(10),pg_temp.cid(20))),0::bigint,'withdrawal removes contact from purpose filter');
select is((public.customer_segment_preview(pg_temp.cid(10),'{}')->>'consented')::int,0,'withdrawal removes contact from marketing audience');
select pg_temp.consent_user(1);
select is(public.prepare_customer_broadcast(pg_temp.cid(10),current_setting('test.consent_delivery')::uuid,
  '{"subject":"Synthetic consent campaign","html":"<p>Synthetic campaign body</p>"}'),null::jsonb,'withdrawal prevents preparing an already claimed marketing delivery');
select throws_ok($$select public.privacy_command(pg_temp.cid(10),'consent',jsonb_build_object('subjectId',pg_temp.cid(31),'purpose','marketing','granted',true,'explicit',true,'noticeRef','legacy'))$$,'22023',null,'legacy API cannot regrant without versioned evidence');
select lives_ok($$select public.record_contact_consent(pg_temp.cid(10),pg_temp.cid(31),pg_temp.cid(40),'granted','manual','subject','Synthetic renewed consent')$$,'new evidence allows regrant');
select ok(public.unsubscribe_marketing_contact(pg_temp.cid(10),pg_temp.cid(31)),'existing unsubscribe still succeeds');
select is((select event from public.consent_events where contact_id=pg_temp.cid(31) order by sequence desc limit 1),'withdrawn','existing unsubscribe creates withdrawal evidence');
reset role;

select throws_ok($$update public.consent_events set evidence_ref='Changed'$$,'42501',null,'immutability trigger also protects privileged updates');
select throws_ok($$delete from public.consent_notice_versions$$,'42501',null,'notice text cannot be deleted');
select is(jsonb_array_length(private.personal_data_export(pg_temp.cid(10),null,array[pg_temp.cid(31)])->'consentHistory'),4,'person export includes complete consent history');
select is(private.personal_data_export(pg_temp.cid(10),null,array[pg_temp.cid(31)])->'contacts'->0->'tags','["synthetic"]'::jsonb,'person export preserves upstream contact tags alongside consent history');
select is(jsonb_array_length(private.crm_person_export(pg_temp.cid(10),jsonb_build_object('name','Somchai Example'))->'crm_person'->'consentHistory'),4,'DSR shared export includes consent evidence');

select pg_temp.consent_user(4);
set local role authenticated;
select is((select count(*) from public.consent_events),0::bigint,'another workspace cannot read consent records');
select is((select count(*) from public.consent_notice_versions),1::bigint,'another workspace only sees its notice');
select throws_ok($$select public.consent_history(pg_temp.cid(10),pg_temp.cid(31))$$,'42501',null,'history RPC rejects foreign workspace');
select throws_ok($$select public.record_contact_consent(pg_temp.cid(10),pg_temp.cid(31),pg_temp.cid(40),'withdrawn')$$,'42501',null,'foreign workspace cannot withdraw');
select pg_temp.consent_user(3);
select is((select count(*) from public.consent_events),0::bigint,'workspace member without CRM rights cannot read records');
select throws_ok($$select public.consent_history(pg_temp.cid(10),pg_temp.cid(31))$$,'42501',null,'history RPC requires CRM rights');
reset role;

select pg_temp.consent_user(1);
set local role authenticated;
select lives_ok($$select public.record_contact_consent(pg_temp.cid(10),pg_temp.cid(31),pg_temp.cid(40),'granted','manual','subject','Synthetic public withdrawal setup')$$,'fresh versioned grant supports public withdrawal');
reset role;
select set_config('request.jwt.claims','{"role":"service_role"}',true);
set local role service_role;
select ok(public.unsubscribe_marketing_public(pg_temp.cid(10),pg_temp.cid(31)),'verified public unsubscribe succeeds');
reset role;
select is((select event from public.consent_events where contact_id=pg_temp.cid(31) order by sequence desc limit 1),'withdrawn','public unsubscribe appends immutable withdrawal history');
select is((select actor_id from public.consent_events where contact_id=pg_temp.cid(31) order by sequence desc limit 1),null::uuid,'public unsubscribe does not invent a staff actor');

set local role service_role;
select is(public.submit_lead_form(repeat('q',43),repeat('a',64),'Malee Example','','malee@example.invalid','','Example enquiry',''),'success','optional unchecked consent does not block enquiry');
reset role;
select is((select count(*) from public.consent_events where contact_id<>pg_temp.cid(31)),0::bigint,'unchecked consent creates no grant');
set local role service_role;
select is(public.submit_lead_form(repeat('q',43),repeat('b',64),'Malee Example','','malee@example.invalid','','Example enquiry','',pg_temp.cid(41)),'invalid','foreign form notice is rejected before writing');
select is(public.submit_lead_form(repeat('q',43),repeat('c',64),'Malee Example','','malee@example.invalid','','Example enquiry','',pg_temp.cid(40),'guardian'),'success','form opened before revision saves the version shown');
reset role;
select is((select count(*) from public.contacts where org_id=pg_temp.cid(10) and email='malee@example.invalid'),1::bigint,'repeat lead reuses exact contact');
select is((select notice_version_id from public.consent_events where contact_id<>pg_temp.cid(31)),pg_temp.cid(40),'lead grant retains rendered version one after version two published');
select is((select given_by from public.consent_events where contact_id<>pg_temp.cid(31)),'guardian','lead grant retains guardian attribution');
select ok((select evidence_ref is not null and actor_id is null and occurred_at is not null from public.consent_events where contact_id<>pg_temp.cid(31)),'public grant has submission evidence and server time without invented staff actor');

create function pg_temp.reject_consent() returns trigger language plpgsql as $$
begin raise exception 'Synthetic consent failure'; end $$;
create trigger reject_consent before insert on public.consent_events for each row execute function pg_temp.reject_consent();
set local role service_role;
select throws_ok($$select public.submit_lead_form(repeat('q',43),repeat('d',64),'Rollback Example','','rollback@example.invalid','','Example enquiry','',pg_temp.cid(40))$$,'P0001','Synthetic consent failure','consent failure aborts the entire lead submission');
reset role;
select is((select count(*) from public.contacts where org_id=pg_temp.cid(10) and email='rollback@example.invalid'),0::bigint,'failed consent leaves no partial contact');
select is((select count(*) from public.lead_submissions where form_id=pg_temp.cid(50)),2::bigint,'failed consent leaves no partial submission');
drop trigger reject_consent on public.consent_events;

insert into public.consent_purposes(org_id,id,key,name) values(pg_temp.cid(10),pg_temp.cid(22),'call_recording','Example recording');
insert into public.consent_notice_versions(org_id,id,purpose_id,version,notice_text,created_by)
  values(pg_temp.cid(10),pg_temp.cid(42),pg_temp.cid(22),1,'Example recording notice',pg_temp.cid(1));
select pg_temp.consent_user(1);
set local role authenticated;
select lives_ok($$select public.record_contact_consent(pg_temp.cid(10),(select id from public.contacts where email='malee@example.invalid'),pg_temp.cid(42),'granted','manual','subject','Synthetic recording evidence')$$,'another purpose is independent of marketing');
reset role;
select lives_ok($$select private.anonymise_contact(pg_temp.cid(10),(select id from public.contacts where org_id=pg_temp.cid(10) and email='malee@example.invalid'))$$,'existing erasure remains usable with immutable evidence');
select is((select event from public.consent_events where contact_id<>pg_temp.cid(31) order by sequence desc limit 1),'withdrawn','erasure appends withdrawal evidence');
select is((select event from public.consent_events where purpose_id=pg_temp.cid(22) order by sequence desc limit 1),'withdrawn','erasure withdraws non-marketing purposes too');

select * from finish();
rollback;
