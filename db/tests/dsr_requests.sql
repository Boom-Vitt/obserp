begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
select set_config('storage.allow_delete_query','true',true);
create function pg_temp.dsr_id(n integer) returns uuid language sql immutable as $$
  select ('d5a00000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.dsr_input(kind text) returns jsonb language sql stable as $$
  select jsonb_build_object('type',kind,'receivedOn','2027-03-01','channel','Synthetic intake',
    'subject',jsonb_build_object('name','Suda Sample','phone','089-876-5432','userId',pg_temp.dsr_id(6)));
$$;
create function pg_temp.dsr_request(key text) returns uuid language sql stable as $$
  select current_setting('test.dsr_'||key)::uuid;
$$;
create function pg_temp.dsr_remember(key text,value text) returns boolean language plpgsql as $$
begin perform set_config('test.dsr_'||key,value,true); return value is not null; end;
$$;
insert into auth.users(id) select pg_temp.dsr_id(n) from generate_series(1,7) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.dsr_id(10),'Synthetic DSR workspace','synthetic-dsr-workspace'),
  (pg_temp.dsr_id(11),'Synthetic separate workspace','synthetic-dsr-separate');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.dsr_id(10),pg_temp.dsr_id(1),'owner'),(pg_temp.dsr_id(10),pg_temp.dsr_id(2),'admin'),
  (pg_temp.dsr_id(10),pg_temp.dsr_id(3),'member'),(pg_temp.dsr_id(11),pg_temp.dsr_id(4),'owner'),
  (pg_temp.dsr_id(10),pg_temp.dsr_id(5),'accountant'),(pg_temp.dsr_id(10),pg_temp.dsr_id(6),'member'),
  (pg_temp.dsr_id(11),pg_temp.dsr_id(6),'member');
insert into public.profiles(id,full_name) values(pg_temp.dsr_id(6),'Suda Sample') on conflict(id) do update set full_name=excluded.full_name;
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.dsr_id(1),'role','authenticated','aal','aal1')::text,true);
insert into public.clients(id,org_id,name) values
  (pg_temp.dsr_id(20),pg_temp.dsr_id(10),'Synthetic client');
insert into public.contacts(id,org_id,client_id,name,phone) values
  (pg_temp.dsr_id(22),pg_temp.dsr_id(10),pg_temp.dsr_id(20),'Suda Sample','089-876-5432'),
  (pg_temp.dsr_id(24),pg_temp.dsr_id(10),pg_temp.dsr_id(20),'Suda Sample','081-234-5678');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.dsr_id(4),'role','authenticated','aal','aal1')::text,true);
insert into public.clients(id,org_id,name) values
  (pg_temp.dsr_id(21),pg_temp.dsr_id(11),'Synthetic unrelated client');
insert into public.contacts(id,org_id,client_id,name,phone) values
  (pg_temp.dsr_id(23),pg_temp.dsr_id(11),pg_temp.dsr_id(21),'Suda Sample','089-876-5432');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.dsr_id(1),'role','authenticated','aal','aal1')::text,true);
insert into public.deals(id,org_id,client_id,title,notes) values(pg_temp.dsr_id(25),pg_temp.dsr_id(10),pg_temp.dsr_id(20),'Synthetic inquiry','Suda Sample requests a sample');
insert into public.projects(id,org_id,client_id,name) values(pg_temp.dsr_id(26),pg_temp.dsr_id(10),pg_temp.dsr_id(20),'Synthetic delivery');
insert into public.quotes(id,org_id,client_id,number) values(pg_temp.dsr_id(27),pg_temp.dsr_id(10),pg_temp.dsr_id(20),'SYNTHETIC-DSR-Q1');
insert into public.invoices(id,org_id,client_id,number) values(pg_temp.dsr_id(28),pg_temp.dsr_id(10),pg_temp.dsr_id(20),'SYNTHETIC-DSR-I1');
insert into public.invoice_snapshots(id,org_id,invoice_id,source_version,number,snapshot,issued_by) values
  (pg_temp.dsr_id(29),pg_temp.dsr_id(10),pg_temp.dsr_id(28),1,'SYNTHETIC-DSR-I1','{"customer":"Suda Sample"}',pg_temp.dsr_id(1));
update public.invoices set issued_snapshot_id=pg_temp.dsr_id(29),status='sent' where id=pg_temp.dsr_id(28);
insert into public.time_entries(id,org_id,project_id,user_id,minutes,notes) values
  (pg_temp.dsr_id(30),pg_temp.dsr_id(10),pg_temp.dsr_id(26),pg_temp.dsr_id(6),60,'Synthetic work'),
  (pg_temp.dsr_id(31),pg_temp.dsr_id(10),pg_temp.dsr_id(26),pg_temp.dsr_id(3),30,'Suda Sample was consulted');
insert into public.vendors(id,org_id,name,phone) values(pg_temp.dsr_id(32),pg_temp.dsr_id(10),'Synthetic vendor','089-876-5432');
insert into public.expense_claims(id,org_id,number,employee,title) values
  (pg_temp.dsr_id(33),pg_temp.dsr_id(10),'SYNTHETIC-DSR-E1',pg_temp.dsr_id(6),'Synthetic travel');
insert into public.expense_lines(id,org_id,claim_id,spent_on,description,amount_satang) values
  (pg_temp.dsr_id(34),pg_temp.dsr_id(10),pg_temp.dsr_id(33),'2027-03-01','Synthetic fare',10000);
insert into public.record_notes(id,org_id,record_type,record_id,author,body) values
  (pg_temp.dsr_id(35),pg_temp.dsr_id(10),'client',pg_temp.dsr_id(20),pg_temp.dsr_id(1),'Suda Sample: synthetic request');
insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by) values
  (pg_temp.dsr_id(36),pg_temp.dsr_id(10),'expense_claim',pg_temp.dsr_id(33),pg_temp.dsr_id(10)||'/expense_claim/'||pg_temp.dsr_id(33)||'/'||pg_temp.dsr_id(36),'synthetic-placeholder.txt',1,'text/plain',pg_temp.dsr_id(6)),
  (pg_temp.dsr_id(37),pg_temp.dsr_id(10),'expense_claim',pg_temp.dsr_id(33),pg_temp.dsr_id(10)||'/expense_claim/'||pg_temp.dsr_id(33)||'/'||pg_temp.dsr_id(37),'synthetic-raster.png',1,'image/png',pg_temp.dsr_id(6)),
  (pg_temp.dsr_id(52),pg_temp.dsr_id(10),'client',pg_temp.dsr_id(20),pg_temp.dsr_id(10)||'/client/'||pg_temp.dsr_id(20)||'/'||pg_temp.dsr_id(52),'synthetic-subject-note.txt',1,'text/plain',pg_temp.dsr_id(6));
insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by) values
  (pg_temp.dsr_id(58),pg_temp.dsr_id(10),'client',pg_temp.dsr_id(20),pg_temp.dsr_id(10)||'/client/'||pg_temp.dsr_id(20)||'/'||pg_temp.dsr_id(58),'synthetic-shared-contract.txt',1,'text/plain',pg_temp.dsr_id(1));
insert into storage.objects(bucket_id,name,owner_id) values('record-attachments',pg_temp.dsr_id(10)||'/client/'||pg_temp.dsr_id(20)||'/'||pg_temp.dsr_id(52),pg_temp.dsr_id(6)::text);
insert into public.ocr_documents(id,org_id,record_type,record_id,attachment_id,raster_attachment_id,page,total_pages,source_sha256,raster_sha256,original_fields,confirmed_fields,field_meta,model,warnings,created_by,review_key) values
  (pg_temp.dsr_id(38),pg_temp.dsr_id(10),'expense_claim',pg_temp.dsr_id(33),pg_temp.dsr_id(36),pg_temp.dsr_id(37),1,1,repeat('a',64),repeat('b',64),'{"name":"Suda Sample"}','{"name":"Suda Sample"}','{}','synthetic-fixture','[]',pg_temp.dsr_id(1),pg_temp.dsr_id(39));
insert into public.agent_conversations(id,org_id,user_id,title,messages) values
  (pg_temp.dsr_id(40),pg_temp.dsr_id(10),pg_temp.dsr_id(6),'Synthetic conversation','[{"role":"user","content":"Suda Sample"}]'),
  (pg_temp.dsr_id(53),pg_temp.dsr_id(10),pg_temp.dsr_id(3),'Synthetic shared mention','[{"role":"user","content":"Call +66898765432 or 089 876 5432"}]'),
  (pg_temp.dsr_id(54),pg_temp.dsr_id(10),pg_temp.dsr_id(6),'Synthetic preference','[{"role":"user","content":"I prefer a morning callback"}]');
insert into public.clients(id,org_id,name) values(pg_temp.dsr_id(55),pg_temp.dsr_id(10),'Synthetic second client');
insert into public.record_notes(id,org_id,record_type,record_id,author,body) values
  (pg_temp.dsr_id(56),pg_temp.dsr_id(10),'client',pg_temp.dsr_id(55),pg_temp.dsr_id(1),'Call +66 (89) 876-5432'),
  (pg_temp.dsr_id(57),pg_temp.dsr_id(10),'client',pg_temp.dsr_id(55),pg_temp.dsr_id(1),'Call 089 876 5432');
insert into public.agent_ocr_results(id,org_id,user_id,result) values(pg_temp.dsr_id(41),pg_temp.dsr_id(10),pg_temp.dsr_id(6),'{"name":"Suda Sample"}');
insert into public.agent_memory_proposals(id,org_id,user_id,conversation_id,content) values(pg_temp.dsr_id(42),pg_temp.dsr_id(10),pg_temp.dsr_id(6),pg_temp.dsr_id(40),'Suda Sample synthetic preference');
insert into public.agent_memories(id,org_id,user_id,content) values(pg_temp.dsr_id(43),pg_temp.dsr_id(10),pg_temp.dsr_id(6),'Suda Sample synthetic preference');
insert into public.inbox_connections(id,org_id,channel) values(pg_temp.dsr_id(44),pg_temp.dsr_id(10),'line');
insert into public.inbox_threads(id,org_id,title,contact_id) values(pg_temp.dsr_id(45),pg_temp.dsr_id(10),'Suda Sample synthetic thread',pg_temp.dsr_id(22));
insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref) values
  (pg_temp.dsr_id(10),pg_temp.dsr_id(22),'marketing',true,false,'Synthetic notice'),
  (pg_temp.dsr_id(10),pg_temp.dsr_id(24),'marketing',true,false,'Synthetic notice');
update public.inbox_threads set order_reference='Suda Sample SYN-360' where id=pg_temp.dsr_id(45);
insert into public.inbox_threads(id,org_id,title,contact_id,order_reference) values
  (pg_temp.dsr_id(60),pg_temp.dsr_id(10),'Synthetic opaque order',pg_temp.dsr_id(22),'SYN-OPAQUE-360'),
  (pg_temp.dsr_id(61),pg_temp.dsr_id(11),'Synthetic foreign order',pg_temp.dsr_id(23),'Suda Sample FOREIGN'),
  (pg_temp.dsr_id(62),pg_temp.dsr_id(10),'Synthetic unrelated order',pg_temp.dsr_id(24),'SYN-OTHER-360');

insert into public.inbox_threads(id,org_id,title,order_reference) values
  (pg_temp.dsr_id(63),pg_temp.dsr_id(10),'Synthetic unlinked subject reference','Suda Sample UNLINKED'),
  (pg_temp.dsr_id(64),pg_temp.dsr_id(10),'Synthetic unlinked opaque reference','SYN-UNLINKED-OPAQUE');
insert into public.inbox_identities(id,org_id,connection_id,thread_id,user_id,conversation_id,display_name,phone) values
  (pg_temp.dsr_id(46),pg_temp.dsr_id(10),pg_temp.dsr_id(44),pg_temp.dsr_id(45),'synthetic-subject','synthetic-thread','Suda Sample','089-876-5432'),
  (pg_temp.dsr_id(65),pg_temp.dsr_id(10),pg_temp.dsr_id(44),pg_temp.dsr_id(63),'synthetic-unlinked-subject','synthetic-unlinked-subject','Suda Sample','089-876-5432'),
  (pg_temp.dsr_id(66),pg_temp.dsr_id(10),pg_temp.dsr_id(44),pg_temp.dsr_id(64),'synthetic-unlinked-opaque','synthetic-unlinked-opaque','Suda Sample','089-876-5432');
insert into public.inbox_messages(id,org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at) values
  (pg_temp.dsr_id(47),pg_temp.dsr_id(10),pg_temp.dsr_id(46),pg_temp.dsr_id(44),'in','text','Suda Sample synthetic message','received',now());
insert into public.telesale_calls(id,org_id,contact_id,agent_id,number,consent,notes) values
  (pg_temp.dsr_id(48),pg_temp.dsr_id(10),pg_temp.dsr_id(22),pg_temp.dsr_id(1),'089-876-5432','given','Suda Sample synthetic call');
insert into public.telesale_calls(id,org_id,agent_id,number,consent,notes) values
  (pg_temp.dsr_id(53),pg_temp.dsr_id(10),pg_temp.dsr_id(1),'+66898765432','given','Synthetic phone-only match');
insert into public.telesale_recordings(id,org_id,call_id,sha256,mime_type,size_bytes,duration_seconds,source) values
  (pg_temp.dsr_id(49),pg_temp.dsr_id(10),pg_temp.dsr_id(48),repeat('c',64),'audio/wav',1,1,'manual');
insert into public.lead_forms(id,org_id,token,name) values(pg_temp.dsr_id(50),pg_temp.dsr_id(10),repeat('Z',43),'Synthetic intake');
insert into public.lead_submissions(id,org_id,form_id,client_id,deal_id,ip_hash) values
  (pg_temp.dsr_id(51),pg_temp.dsr_id(10),pg_temp.dsr_id(50),pg_temp.dsr_id(20),pg_temp.dsr_id(25),repeat('d',64));

select ok(not has_function_privilege('anon','public.dsr_command(uuid,text,jsonb)','execute'),'anonymous DSR execution is denied');
select ok(not has_function_privilege('service_role','public.dsr_command(uuid,text,jsonb)','execute'),'service role cannot bypass the actor gate');
select ok((select bool_and(relrowsecurity and relforcerowsecurity) from pg_class where relname in ('dsr_settings','dsr_requests','dsr_events')),'DSR tables force RLS');
set local role authenticated;
select ok(pg_temp.dsr_remember('access',public.dsr_command(pg_temp.dsr_id(10),'create',pg_temp.dsr_input('access'))->>'id'),'create access request');
select is((select due_on from public.dsr_requests where id=pg_temp.dsr_request('access')),'2027-03-31'::date,'default deadline is 30 calendar days after receipt');
select is((select verification_status from public.dsr_requests where id=pg_temp.dsr_request('access')),'pending','new requests await identity verification');
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'export',jsonb_build_object('id',pg_temp.dsr_request('access')))$$,'42501',null,'unverified subjects cannot be exported');
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'find',jsonb_build_object('id',pg_temp.dsr_request('access')))$$,'42501',null,'unverified subjects cannot be searched');
select throws_ok($$insert into public.dsr_events(org_id,request_id,action,actor_id) values(pg_temp.dsr_id(10),pg_temp.dsr_request('access'),'forged',auth.uid())$$,'42501',null,'history cannot be forged directly');
select throws_ok($$update public.dsr_requests set outcome='fulfilled' where id=pg_temp.dsr_request('access')$$,'42501',null,'request mutations are command-only');
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'create',pg_temp.dsr_input('access')||'{"idCard":"forbidden"}')$$,'22023',null,'identity document payloads are rejected');
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'create',jsonb_set(pg_temp.dsr_input('access'),'{subject,phone}','{}'))$$,'22023',null,'subject identifiers must be strings');
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'create',jsonb_set(pg_temp.dsr_input('access'),'{subject,userId}',to_jsonb(pg_temp.dsr_id(4))))$$,'22023',null,'a user outside the workspace cannot be selected');
select lives_ok($$select public.dsr_command(pg_temp.dsr_id(10),'verify',jsonb_build_object('id',pg_temp.dsr_request('access'),'status','verified','method','Existing contact callback'))$$,'record identity method and verifier without an image');
select is((select verified_by from public.dsr_requests where id=pg_temp.dsr_request('access')),pg_temp.dsr_id(1),'verification records the authenticated actor');
select ok(pg_temp.dsr_remember('bundle',public.dsr_command(pg_temp.dsr_id(10),'export',jsonb_build_object('id',pg_temp.dsr_request('access')))::text),'export the fake person');
select is(current_setting('test.dsr_bundle')::jsonb#>'{modules,crm_person,contacts}'->0->>'id',pg_temp.dsr_id(22)::text,'bundle carries the shared CRM person export for the matched contact');
select is(jsonb_array_length(current_setting('test.dsr_bundle')::jsonb#>'{modules,crm_person,contacts}'),1,'shared CRM export excludes other people');
select ok(current_setting('test.dsr_bundle')::jsonb#>'{modules,crm_person}' ?& array['channelIdentities','channelMessages'],'shared CRM export includes channel conversations');
select is(jsonb_array_length(current_setting('test.dsr_bundle')::jsonb->'modules'->'contacts'),1,'exact identifier excludes a different person with the same name');
select is(jsonb_array_length(current_setting('test.dsr_bundle')::jsonb->'modules'->'invoices'),1,'export includes linked invoice');
select is(jsonb_array_length(current_setting('test.dsr_bundle')::jsonb->'modules'->'telesale_calls'),2,'Thai local phone matches canonical phone without a contact link');
select is(jsonb_array_length(current_setting('test.dsr_bundle')::jsonb->'modules'->'time_entries'),2,'export finds timesheets and mentions');
select is(jsonb_array_length(current_setting('test.dsr_bundle')::jsonb->'modules'->'record_attachments'),4,'export includes attachment metadata');
select ok((select bool_and(jsonb_array_length(value)>0) from jsonb_each(current_setting('test.dsr_bundle')::jsonb->'modules') where key in ('team_members','vendors','expense_claims','expense_lines','ocr_documents','agent_conversations','agent_ocr_results','agent_memories','agent_memory_proposals','telesale_calls','telesale_recordings','inbox_threads','inbox_identities','inbox_messages','lead_submissions','record_notes','quotes')),'export covers every seeded module with matches');
select ok(not(current_setting('test.dsr_bundle')::jsonb->'modules' ? 'inbox_credentials'),'export excludes connection credentials');
select ok(not(current_setting('test.dsr_bundle')::jsonb->'modules'->'clients'->0 ? 'portal_token'),'bundle excludes customer portal bearer credentials');
select ok(not(current_setting('test.dsr_bundle')::jsonb->'modules'->'record_attachments'->0 ? 'path'),'bundle excludes internal storage paths');
select is(public.dsr_command(pg_temp.dsr_id(10),'settings','{"deadlineDays":45}')->>'deadlineDays','45','deadline can be configured');
select ok(pg_temp.dsr_remember('refusal',public.dsr_command(pg_temp.dsr_id(10),'create',pg_temp.dsr_input('objection'))->>'id'),'create another request');
select is((select due_on from public.dsr_requests where id=pg_temp.dsr_request('refusal')),'2027-04-15'::date,'configured deadline applies to new requests');
select is((select due_on from public.dsr_requests where id=pg_temp.dsr_request('access')),'2027-03-31'::date,'existing deadline is unchanged');
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'close',jsonb_build_object('id',pg_temp.dsr_request('refusal'),'outcome','refused','reason','  '))$$,'22023',null,'refusal requires a reason');
select lives_ok($$select public.dsr_command(pg_temp.dsr_id(10),'close',jsonb_build_object('id',pg_temp.dsr_request('refusal'),'outcome','refused','reason','Synthetic legal review reference'))$$,'record a reasoned refusal');
select is(public.dsr_command(pg_temp.dsr_id(10),'refused_requests')->0->>'reason','Synthetic legal review reference','refusal reason feeds ROPA');
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'erase',jsonb_build_object('id',pg_temp.dsr_request('access'),'confirmed',true))$$,'22023',null,'access request cannot authorize erasure');
select ok(pg_temp.dsr_remember('erase',public.dsr_command(pg_temp.dsr_id(10),'create',pg_temp.dsr_input('erasure'))->>'id'),'create erasure request');
select public.dsr_command(pg_temp.dsr_id(10),'verify',jsonb_build_object('id',pg_temp.dsr_request('erase'),'status','verified','method','Existing contact callback')) is not null;
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'erase',jsonb_build_object('id',pg_temp.dsr_request('erase')))$$,'22023',null,'direct RPC erasure also requires confirmation');
select ok(pg_temp.dsr_remember('erasure',public.dsr_command(pg_temp.dsr_id(10),'erase',jsonb_build_object('id',pg_temp.dsr_request('erase'),'confirmed',true))::text),'execute erasure');
select is((select name from public.contacts where id=pg_temp.dsr_id(22)),'Erased person','linked contact is anonymised');
select ok((select email is null and phone is null and do_not_call and anonymised_at is not null from public.contacts where id=pg_temp.dsr_id(22)),'contact identifiers removed, marketing blocked and marked by the shared erase action');
select is((select count(*) from public.audit_log where entity='privacy_personal_data' and action='erased' and entity_id=pg_temp.dsr_id(22)),1::bigint,'the CRM erase action ran once and wrote its own audit entry');
select is((select anonymised_at from public.contacts where id=pg_temp.dsr_id(24)),null,'same-name person is not marked erased');
select is((select order_reference from public.inbox_threads where id=pg_temp.dsr_id(45)),null::text,'verified subject identifiers are removed from free-text order references');
select is(public.inbox_customer_context(pg_temp.dsr_id(10),pg_temp.dsr_id(45))->>'marketing','withdrawn','approved erasure withdraws shared marketing consent');
select is((public.customer_segment_preview(pg_temp.dsr_id(10),'{}')->>'consented')::integer,1,'erased contact leaves broadcast eligibility while unrelated consent remains');

select is((select order_reference from public.inbox_threads where id=pg_temp.dsr_id(60)),null::text,'shared contact erasure clears all its saved order references');
select is((select order_reference from public.inbox_threads where id=pg_temp.dsr_id(63)),null::text,'known identifier is cleared in a matched thread without a stored contact');
select is((select order_reference from public.inbox_threads where id=pg_temp.dsr_id(64)),'SYN-UNLINKED-OPAQUE','opaque reference survives broader matching without a stored-contact erasure');
select is((select order_reference from public.inbox_threads where id=pg_temp.dsr_id(62)),'SYN-OTHER-360','unrelated customer order reference is untouched');
select ok(not has_function_privilege('authenticated','private.crm_person_erase(uuid,jsonb,jsonb)','execute'),'CRM erasure helper remains private');

select is((select name from public.contacts where id=pg_temp.dsr_id(24)),'Suda Sample','same-name person is unchanged');
select is((select count(*) from public.invoices where id=pg_temp.dsr_id(28)),1::bigint,'issued invoice is retained');
select ok(exists(select 1 from jsonb_array_elements(current_setting('test.dsr_erasure')::jsonb->'modules') where value->>'module'='invoices' and value->>'action'='kept' and length(value->>'reason')>0),'retention response explains why invoices remain');
select is((select count(*) from public.time_entries where id=pg_temp.dsr_id(30)),0::bigint,'unbilled subject timesheet is erased');
select is((select count(*) from public.time_entries where id=pg_temp.dsr_id(31)),1::bigint,'another person timesheet mentioning the subject is retained for review');
select ok((select full_name='Suda Sample' from public.profiles where id=pg_temp.dsr_id(6)),'global profile is preserved across workspaces');
select is((select body from public.record_notes where id=pg_temp.dsr_id(35)),'[erased]: synthetic request','notes use shared literal redaction');
select is((select body from public.record_notes where id=pg_temp.dsr_id(56)),'Call [erased]','unlinked international phone mention is found and redacted');
select is((select body from public.record_notes where id=pg_temp.dsr_id(57)),'Call [erased]','unlinked local formatted phone mention is found and redacted');
reset role;
select is((select count(*) from public.agent_conversations where id in (pg_temp.dsr_id(40),pg_temp.dsr_id(54))),0::bigint,'subject-owned assistant rows are erased even without literal identifiers');
select is((select count(*) from public.agent_memories where id=pg_temp.dsr_id(43)),0::bigint,'subject-owned assistant memory is erased');
select is((select messages from public.agent_conversations where id=pg_temp.dsr_id(53)),'[{"role":"user","content":"Call [erased] or [erased]"}]'::jsonb,'other user conversation keeps its structure while equivalent phone forms are redacted');
set local role authenticated;
select ok(strpos((public.dsr_command(pg_temp.dsr_id(10),'find',jsonb_build_object('id',pg_temp.dsr_request('erase')))->'modules'->'agent_conversations')::text,'Suda Sample')=0,'assistant JSON is redacted without breaking its shape');
select is(public.dsr_command(pg_temp.dsr_id(10),'erase',jsonb_build_object('id',pg_temp.dsr_request('erase'),'confirmed',true)),current_setting('test.dsr_erasure')::jsonb,'erasure retry returns its stored result');
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'attachment_cleanup',jsonb_build_object('id',pg_temp.dsr_request('erase'),'attachmentId',pg_temp.dsr_id(58)))$$,'22023',null,'shared company attachment is not authorized for subject cleanup');
select is((select count(*) from public.record_attachments where id=pg_temp.dsr_id(58)),1::bigint,'unrelated shared attachment remains');
select ok(exists(select 1 from jsonb_array_elements(current_setting('test.dsr_erasure')::jsonb->'modules') where value->>'module'='record_attachments' and value->>'action'='kept' and value->>'reason' like '%shared files require manual retention review%'),'retention report explains shared attachment review');
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'attachment_cleanup',jsonb_build_object('id',pg_temp.dsr_request('erase'),'attachmentId',pg_temp.dsr_id(36)))$$,'22023',null,'financial attachment cleanup is not authorized');
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'attachment_erased',jsonb_build_object('id',pg_temp.dsr_request('erase'),'attachmentId',pg_temp.dsr_id(52)))$$,'22023',null,'attachment acknowledgement requires a prepared plan');
delete from storage.objects where bucket_id='record-attachments' and name=pg_temp.dsr_id(10)||'/client/'||pg_temp.dsr_id(20)||'/'||pg_temp.dsr_id(52);
select is((select count(*) from storage.objects where bucket_id='record-attachments' and name=pg_temp.dsr_id(10)||'/client/'||pg_temp.dsr_id(20)||'/'||pg_temp.dsr_id(52)),1::bigint,'unprepared object cannot be deleted by the DSR policy');
select is(public.dsr_command(pg_temp.dsr_id(10),'attachment_cleanup',jsonb_build_object('id',pg_temp.dsr_request('erase'),'attachmentId',pg_temp.dsr_id(52)))->>'id',pg_temp.dsr_id(52)::text,'prepare eligible attachment cleanup');
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'attachment_erased',jsonb_build_object('id',pg_temp.dsr_request('erase'),'attachmentId',pg_temp.dsr_id(52)))$$,'22023',null,'surviving hosted object blocks attachment acknowledgement');
delete from storage.objects where bucket_id='record-attachments' and name=pg_temp.dsr_id(10)||'/client/'||pg_temp.dsr_id(20)||'/'||pg_temp.dsr_id(52);
select is((select count(*) from storage.objects where bucket_id='record-attachments' and name=pg_temp.dsr_id(10)||'/client/'||pg_temp.dsr_id(20)||'/'||pg_temp.dsr_id(52)),0::bigint,'prepared exact object can be deleted even when another member uploaded it');
select lives_ok($$select public.dsr_command(pg_temp.dsr_id(10),'attachment_erased',jsonb_build_object('id',pg_temp.dsr_request('erase'),'attachmentId',pg_temp.dsr_id(52)))$$,'acknowledge byte cleanup and remove eligible metadata');
select is((select count(*) from public.record_attachments where id=pg_temp.dsr_id(52)),0::bigint,'eligible attachment metadata removed after acknowledgement');
select is((select count(*) from public.record_attachments where id=pg_temp.dsr_id(36)),1::bigint,'financial evidence attachment remains');
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'recording_erased',jsonb_build_object('id',pg_temp.dsr_request('erase'),'recordingId',pg_temp.dsr_id(49)))$$,'22023',null,'recording cannot be acknowledged before storage metadata is removed');
delete from public.telesale_recordings where org_id=pg_temp.dsr_id(10) and id=pg_temp.dsr_id(49);
select lives_ok($$select public.dsr_command(pg_temp.dsr_id(10),'recording_erased',jsonb_build_object('id',pg_temp.dsr_request('erase'),'recordingId',pg_temp.dsr_id(49)))$$,'verified storage cleanup is acknowledged and audited');
select is((select count(*) from public.dsr_events where request_id=pg_temp.dsr_request('erase') and action='recording_erased'),1::bigint,'storage cleanup has DSR history');
select ok((select count(*)>0 from public.audit_log where entity='dsr_request' and action='erase'),'erasure creates an audit entry');
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary) values(pg_temp.dsr_id(10),auth.uid(),'dsr_request','erase','Forged')$$,'42501',null,'DSR audit events cannot be forged');

select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.dsr_id(3),'role','authenticated','aal','aal1')::text,true);
select is((select count(*) from public.dsr_requests),0::bigint,'members cannot see the inbox through RLS');
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'list')$$,'42501',null,'members cannot execute DSR commands');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.dsr_id(5),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'list')$$,'42501',null,'accountants cannot execute DSR commands');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.dsr_id(4),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'list')$$,'42501',null,'other-workspace owner cannot read requests');
select is((select count(*) from public.dsr_requests),0::bigint,'other-workspace owner sees no rows');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.dsr_id(2),'role','authenticated','aal','aal1')::text,true);
select is(jsonb_array_length(public.dsr_command(pg_temp.dsr_id(10),'list')->'requests'),3,'admin can access inbox');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.dsr_id(1),'role','authenticated')::text,true);
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'list')$$,'42501',null,'unknown session assurance is denied');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.dsr_id(1),'role','authenticated','aal','aal1')::text,true);
select ok(pg_temp.dsr_remember('rollback',public.dsr_command(pg_temp.dsr_id(10),'create',pg_temp.dsr_input('access'))->>'id'),'prepare audit rollback request');
reset role;
update public.dsr_requests set due_on=timezone('Asia/Bangkok',now())::date-1,received_on=timezone('Asia/Bangkok',now())::date-31 where id=pg_temp.dsr_request('access');
create function pg_temp.reject_dsr_audit() returns trigger language plpgsql as $$begin if new.entity='dsr_request' then raise exception 'Synthetic DSR audit failure'; end if; return new; end;$$;
create trigger synthetic_dsr_audit_failure before insert on public.audit_log for each row execute function pg_temp.reject_dsr_audit();
set local role authenticated;
select is(public.dsr_command(pg_temp.dsr_id(10),'deadlines')->>'overdue','1','dashboard counts overdue requests in Bangkok calendar dates');
select throws_ok($$select public.dsr_command(pg_temp.dsr_id(10),'verify',jsonb_build_object('id',pg_temp.dsr_request('rollback'),'status','verified','method','Synthetic check'))$$,'P0001','Synthetic DSR audit failure','audit failure aborts verification');
select is((select verification_status from public.dsr_requests where id=pg_temp.dsr_request('rollback')),'pending','failed audit rolls back state');
select is((select count(*) from public.dsr_events where request_id=pg_temp.dsr_request('rollback')),1::bigint,'failed audit rolls back history');
reset role;
select is((select order_reference from public.inbox_threads where id=pg_temp.dsr_id(61)),'Suda Sample FOREIGN','other workspace order reference is untouched');
select is((select phone from public.contacts where id=pg_temp.dsr_id(23)),'089-876-5432','other-workspace person remains unchanged');
select * from finish();
rollback;
