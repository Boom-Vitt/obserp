begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into auth.users(id) values
 ('f3401000-0000-4000-8000-000000000001'),
 ('f3401000-0000-4000-8000-000000000002'),
 ('f3401000-0000-4000-8000-000000000003');
insert into auth.sessions(id,user_id,created_at,updated_at) values
 ('f3401000-0000-4000-8000-000000000134','f3401000-0000-4000-8000-000000000002',now(),now());
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
select gen_random_uuid(),id,'totp','verified',now(),now() from auth.users where id::text like 'f3401000-%';
insert into public.organizations(id,name,slug) values
 ('f3401000-0000-4000-8000-000000000010','Synthetic action matrix','synthetic-action-matrix');
insert into public.memberships(org_id,user_id,role) values
 ('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000001','owner'),
 ('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','member'),
 ('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000003','member');
insert into public.roles(key,name_en,name_th,base_role,position,org_id)
 select 'custom_340000000001','Synthetic viewer','ผู้ดูข้อมูลทดสอบ','member',max(position)+1,'f3401000-0000-4000-8000-000000000010' from public.roles;
insert into public.role_permissions(role_key,permission_key)
 select 'custom_340000000001',key from public.permissions where key like '%:access';
delete from public.user_roles where org_id='f3401000-0000-4000-8000-000000000010' and user_id='f3401000-0000-4000-8000-000000000002';
insert into public.user_roles(org_id,user_id,role_key) values
 ('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','custom_340000000001');
insert into public.clients(id,org_id,name) values
 ('f3401000-0000-4000-8000-000000000020','f3401000-0000-4000-8000-000000000010','Synthetic client');
insert into public.contacts(id,org_id,client_id,name) values
 ('f3401000-0000-4000-8000-000000000021','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000020','Synthetic contact');
insert into public.contacts(id,org_id,client_id,name) values
 ('f3401000-0000-4000-8000-000000000022','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000020','Synthetic consent contact');
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days) values
 ('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000003',2026,'f3401000-0000-4000-8000-000000000002',10);
insert into public.hr_leave_requests(id,org_id,employee_id,year,leave_date,reason,charged_half_days) values
 ('f3401000-0000-4000-8000-000000000030','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000003',2026,'2026-11-20','Synthetic leave request',2);

insert into public.saved_views(id,org_id,user_id,module,name) values
 ('f3401000-0000-4000-8000-000000000040','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','clients','Synthetic saved view');
insert into public.projects(id,org_id,name) values
 ('f3401000-0000-4000-8000-000000000041','f3401000-0000-4000-8000-000000000010','Synthetic notification project');
insert into public.tickets(id,org_id,project_id,reporter,title) values
 ('f3401000-0000-4000-8000-000000000042','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000041','f3401000-0000-4000-8000-000000000001','Synthetic notification ticket');
insert into public.ticket_notifications(id,org_id,recipient_id,ticket_id,kind,message) values
 ('f3401000-0000-4000-8000-000000000043','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','f3401000-0000-4000-8000-000000000042','assigned','Synthetic ticket notification');
insert into public.notifications(id,org_id,recipient_id,event,message) values
 ('f3401000-0000-4000-8000-000000000044','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','new_sign_in','Synthetic notification');

insert into public.agent_conversations(id,org_id,user_id,title) values
 ('f3401000-0000-4000-8000-000000000070','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','Synthetic append-only conversation');
insert into public.agent_memory_proposals(id,org_id,user_id,conversation_id,content) values
 ('f3401000-0000-4000-8000-000000000071','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','f3401000-0000-4000-8000-000000000070','Synthetic memory proposal');
insert into public.expense_claims(id,org_id,number,employee,title) values
 ('f3401000-0000-4000-8000-000000000050','f3401000-0000-4000-8000-000000000010','EXP-SYNTHETIC-CONTENT','f3401000-0000-4000-8000-000000000002','Synthetic document content');
insert into public.ocr_vendor_templates(org_id,created_by,vendor_key,vendor) values
 ('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','synthetic-vendor','Synthetic existing vendor');
insert into public.ocr_review_queue(id,org_id,created_by,name,page,source_object,source_size,source_mime,raster_object,raster_size,raster_mime) values
 ('f3401000-0000-4000-8000-000000000140','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','synthetic-pending.png',
 jsonb_build_object('page',1,'totalPages',1,'fields',jsonb_build_object('vendor','Synthetic vendor','date',null,'documentNumber',null,'description',null,'subtotalSatang',null,'vatSatang',null,'totalSatang',null),
 'text','Synthetic evidence','model','synthetic-test-model','warnings','[]'::jsonb,'sourceSha256',repeat('a',64),'rasterSha256',repeat('b',64)),
 'f3401000-0000-4000-8000-000000000141',1,'image/png','f3401000-0000-4000-8000-000000000142',1,'image/png');
create function pg_temp.permission_queue_draft() returns jsonb language sql as $$
 select jsonb_build_object('vendor','Synthetic reviewed vendor','date','','documentNumber','','description','','total','','vat','','subtotal','','taxId','','branch','','currency','','wht','');
$$;
insert into public.drive_folders(id,org_id,name,created_by) values
 ('f3401000-0000-4000-8000-000000000090','f3401000-0000-4000-8000-000000000010','Synthetic guarded folder','f3401000-0000-4000-8000-000000000002');
insert into public.drive_files(id,org_id,name,created_by) values
 ('f3401000-0000-4000-8000-000000000091','f3401000-0000-4000-8000-000000000010','synthetic.txt','f3401000-0000-4000-8000-000000000002');
insert into public.video_meetings(id,org_id,title,scheduled_start,scheduled_end,scheduled_date,organizer_id) values
 ('f3401000-0000-4000-8000-000000000092','f3401000-0000-4000-8000-000000000010','Synthetic guarded meeting','2026-11-21T03:00:00Z','2026-11-21T04:00:00Z','2026-11-21','f3401000-0000-4000-8000-000000000002');
insert into public.video_meeting_participants(org_id,meeting_id,user_id,invited,admission_status) values
 ('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000092','f3401000-0000-4000-8000-000000000003',false,'waiting');
insert into public.video_meeting_signals(org_id,meeting_id,sender_id,sender_session_id,kind,payload,created_at) values
 ('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000092','f3401000-0000-4000-8000-000000000002','f3401000-0000-4000-8000-000000000132','bye','{}',now()-interval '11 minutes');
insert into public.clinic_services(org_id,id,name,slot_minutes) values
 ('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000093','Synthetic guarded service',30);
insert into public.clinic_appointments(org_id,id,client_id,practitioner_id,service_id,starts_at,ends_at,created_by) values
 ('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000094','f3401000-0000-4000-8000-000000000020','f3401000-0000-4000-8000-000000000003','f3401000-0000-4000-8000-000000000093','2026-11-21T03:00:00Z','2026-11-21T03:30:00Z','f3401000-0000-4000-8000-000000000002');
insert into public.clinic_waitlist(org_id,id,client_id,service_id) values
 ('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000112','f3401000-0000-4000-8000-000000000020','f3401000-0000-4000-8000-000000000093');
insert into public.outbound_events(org_id,event_type,payload) values
 ('f3401000-0000-4000-8000-000000000010','appointment.reminder','{"appointmentId":"f3401000-0000-4000-8000-000000000094"}');
insert into public.activities(id,org_id,owner,type,body) values
 ('f3401000-0000-4000-8000-000000000096','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','note','Synthetic shared activity');
insert into public.activities(id,org_id,owner,type,body,record_type,record_id) values
 ('f3401000-0000-4000-8000-000000000098','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000003','note','Synthetic linked activity','client','f3401000-0000-4000-8000-000000000020');
insert into public.knowledge_notes(id,org_id,slug,title,body,author_id,updated_by) values
 ('f3401000-0000-4000-8000-000000000110','f3401000-0000-4000-8000-000000000010','synthetic-permission-note','Synthetic guarded note','Initial note','f3401000-0000-4000-8000-000000000002','f3401000-0000-4000-8000-000000000002');
insert into public.knowledge_notes(id,org_id,slug,title,kind,log_date,author_id,updated_by) values
 ('f3401000-0000-4000-8000-000000000111','f3401000-0000-4000-8000-000000000010','synthetic-daily-permission-note','Synthetic daily note','daily','2026-11-13','f3401000-0000-4000-8000-000000000002','f3401000-0000-4000-8000-000000000001');
insert into public.knowledge_note_links(org_id,source_note_id,target_kind,target_ref,display_label) values
 ('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000110','note','synthetic-target','Synthetic target');
create function pg_temp.permission_ocr_document() returns jsonb language sql as $$
 select jsonb_build_object('id','f3401000-0000-4000-8000-000000000100','record_type','expense_claim','record_id','f3401000-0000-4000-8000-000000000050',
  'attachment_id','f3401000-0000-4000-8000-000000000101','raster_attachment_id','f3401000-0000-4000-8000-000000000102','review_key','f3401000-0000-4000-8000-000000000103',
  'page',1,'total_pages',1,'source_sha256',repeat('a',64),'raster_sha256',repeat('b',64),'original_fields','{}'::jsonb,'confirmed_fields','{}'::jsonb,
  'field_meta','{}'::jsonb,'model','synthetic-test-model','warnings','[]'::jsonb);
$$;
create function pg_temp.permission_ocr_attachment() returns jsonb language sql as $$
 select jsonb_build_object('id','f3401000-0000-4000-8000-000000000101',
  'path','f3401000-0000-4000-8000-000000000010/expense_claim/f3401000-0000-4000-8000-000000000050/f3401000-0000-4000-8000-000000000101',
  'filename','synthetic-source.png','size',1,'content_type','image/png','raster',jsonb_build_object('id','f3401000-0000-4000-8000-000000000102',
  'path','f3401000-0000-4000-8000-000000000010/expense_claim/f3401000-0000-4000-8000-000000000050/f3401000-0000-4000-8000-000000000102',
  'filename','synthetic-raster.png','size',1,'content_type','image/png'));
$$;

select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000001","aal":"aal2"}',true);
insert into public.chat_channels(id,org_id,kind,name,created_by) values
 ('f3401000-0000-4000-8000-000000000080','f3401000-0000-4000-8000-000000000010','public','Synthetic guarded channel','f3401000-0000-4000-8000-000000000002');
insert into public.chat_channel_members(org_id,channel_id,user_id) values
 ('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000080','f3401000-0000-4000-8000-000000000002');
insert into public.chat_messages(id,org_id,channel_id,author_id,body) values
 ('f3401000-0000-4000-8000-000000000081','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000080','f3401000-0000-4000-8000-000000000002','Synthetic guarded message');
select set_config('request.jwt.claims','',true);

select is((select count(*)::integer from public.permissions where key not like 'kb:%'),305,'all modules expose five permissions');
select is(private.module_for_table('document_sections','{"kind":"section","quote_id":"synthetic"}'::jsonb),'quotes','section kind does not shadow its quote module');
select is(private.module_for_table('document_public_refs','{"kind":"invoice"}'::jsonb),'finance','public references follow their document kind');
select is(private.module_for_table('record_notes','{"record_type":"expense_claim"}'::jsonb),'expenses','record notes follow the expense module');
select is(private.module_for_table('activities','{"client_id":"synthetic"}'::jsonb),'clients','legacy activities follow their client module');
select is(private.module_for_table('saved_views','{"module":"clients"}'::jsonb),'clients','saved views follow their module');
select is(private.module_for_table('month_end_tasks'),'finance','month-end work follows finance');
select is(private.module_for_table('commission_plans'),'finance','commission plans follow finance');
select is(private.module_for_table('audit_crosschecks'),'audit','crosschecks follow audit');
select is(private.module_for_table('member_cost_rates'),'finance','labor costs follow existing finance data authority');
select is(private.module_for_table('work_routing'),'projects','work routing follows projects');
select is(private.module_for_table(t),m,'new schema table maps to its existing module: '||t) from (values
 ('ocr_review_queue','documents'),('clinic_patients','clinic'),('clinic_fhir_resources','clinic'),('clinic_fhir_imports','clinic'),('clinic_fhir_links','clinic'),('clinic_settings','appointments'),('clinic_days_off','appointments'),('clinic_waitlist','appointments'),
 ('invoice_tax_replacements','finance'),('payment_slip_corrections','finance'),('year_end_preferences','finance'),('customer_segments','clients'),('agent_definitions','assistant'),
 ('recurring_journals','finance'),('recurring_journal_postings','finance'),('gl_budgets','finance'),('vat_filings','finance'),
 ('vendor_payment_certificates','purchases'),('commission_plan_members','finance'),('commission_plan_excluded_products','finance'),
 ('chat_message_history','chat'),('chat_typing','chat'),('inbox_sla_cycles','crm_inbox'),
 ('payroll_tax_certificates','payroll'),('telesale_target_history','telesale')) expected(t,m);
select is(private.module_for_table('ai_outputs','{"entity":"deal"}'::jsonb),'deals','AI deal evidence follows the deal module');
select is(private.module_for_table('ai_outputs','{"entity":"meeting","kind":"meeting_intake"}'::jsonb),'intake','AI meeting evidence follows the intake module');
select is(private.module_for_table('ocr_documents','{"record_type":"expense_claim"}'::jsonb),'expenses','OCR accounting review follows its destination module');
select is((select string_agg(r.table_name,', ' order by r.table_name) from private.guardrail_table_rules r
 where r.schema_name='public' and r.access_kind='module' and not exists(
  select 1 from pg_catalog.pg_policy p where p.polrelid=to_regclass('public.'||r.table_name) and p.polname='module_view')),null::text,
 'every existing module registry table has an action-matrix view policy');
select is((select string_agg(r.table_name,', ' order by r.table_name) from private.guardrail_table_rules r
 where r.schema_name='public' and r.access_kind='module'
 and r.table_name not in ('drive_access_log','ticket_events','report_deliveries','lead_assignment_history') and not exists(
  select 1 from pg_catalog.pg_trigger g where g.tgrelid=to_regclass('public.'||r.table_name) and g.tgname='guard_module_action')),null::text,
 'every existing mutable module registry table has the action guard');
select ok(not has_function_privilege('anon','private.has_module_action(uuid,text,text)','EXECUTE'),'anonymous callers cannot query the permission gate');
select ok(not has_function_privilege('service_role','private.require_module_action(uuid,text,text)','EXECUTE'),'the interactive gate is not exposed to service callers');
select ok(not exists(select 1 from public.role_permissions rp join public.roles r on r.key=rp.role_key
 where r.key in ('owner','admin','accountant','hr','telesale','warehouse','sales','technology_ops','member','clinic_staff','practitioner')
 and (r.key,rp.permission_key) not in (('accountant','hospital_finance:access'),('telesale','quotes:access'),('technology_ops','workflows:access'))
 and rp.permission_key like '%:access' and exists(
  select 1 from unnest(array['create','edit','approve','delete']) action where not (
   -- Item 63 (20261231001000, 20261231006395, 20261231006396) cut these four built-ins back to their 29-role matrix
   -- lines; builtin_role_matrix.sql pins their exact sets. 20261231098820 and 20261231098860 give member, hr,
   -- clinic_staff and practitioner leave access, create and approve only, also pinned there. Item 184
   -- (20261231098900) caps hr, clinic_staff and practitioner workspace modules at the staff table level.
   rp.role_key in ('sales','telesale','accountant','warehouse','member','hr','clinic_staff','practitioner') or rp.permission_key='leave:access')
  and not exists(
   select 1 from public.role_permissions ap where ap.role_key=rp.role_key and ap.permission_key=split_part(rp.permission_key,':',1)||':'||action))),
 'owner, admin and technology_ops retain all actions in their previously assigned modules');
select results_eq($$select role_key,permission_key from public.role_permissions
  where (role_key='telesale' and permission_key like 'quotes:%')
     or (role_key='accountant' and permission_key like 'hospital_finance:%') order by 1,2$$,
  $$select * from (values ('accountant','hospital_finance:access'),('accountant','hospital_finance:create'),
    ('accountant','hospital_finance:edit'),('telesale','quotes:access'),('telesale','quotes:create'),('telesale','quotes:edit')) grants order by 1,2$$,
  'two additions to legacy roles carry only their specified actions');
select is(array(select permission_key::text from public.role_permissions where role_key='telesale' and permission_key like 'crm_inbox:%' order by 1),
  array['crm_inbox:access'],'telesale holds the CRM inbox read-only (29-role matrix line 55)');

select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
set local role authenticated;
select ok(private.has_module_action('f3401000-0000-4000-8000-000000000010',split_part(key,':',1),'access'),'custom view allowed for '||key)
 from public.permissions where key like '%:access';
select ok(not private.has_module_action('f3401000-0000-4000-8000-000000000010',split_part(key,':',1),split_part(key,':',2)),'custom write denied for '||key)
 from public.permissions where key not like '%:access' and key not like 'kb:%';
select is((select count(*)::integer from public.clients where id='f3401000-0000-4000-8000-000000000020'),1,'view-only role may read its module rows');
select throws_ok($$insert into public.clients(org_id,name) values('f3401000-0000-4000-8000-000000000010','Refused client')$$,
 -- Item 63 (20261231006350 private.guard_crm_site_write) checks clients:create at the row's site first.
 '42501',null,'direct insert requires create permission');
select throws_ok($$update public.clients set name='Refused edit' where id='f3401000-0000-4000-8000-000000000020'$$,
 '42501','Module action permission required','direct update requires edit permission');
select throws_ok($$delete from public.contacts where id='f3401000-0000-4000-8000-000000000021'$$,
 '42501','Module action permission required','direct delete requires delete permission');
-- 522 checks the assigned manager's effective leave approval before reaching the HR update trigger.
select throws_ok($$select public.hr_transition_leave('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000030','approved')$$,
 'P0001','Only the assigned manager may decide leave','a view-only role assigned as manager cannot approve leave');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
select throws_ok($$select public.register_mobile_push('f3401000-0000-4000-8000-000000000010',repeat('ab',32),'th')$$,'42501','Module action permission required','notification view cannot enroll mobile delivery through its RPC');
select throws_ok($$select public.refresh_mobile_push('f3401000-0000-4000-8000-000000000010',repeat('cd',32),'en')$$,'42501','Module action permission required','notification view cannot refresh mobile delivery through its RPC');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
select throws_ok($$update public.ocr_review_queue set draft=pg_temp.permission_queue_draft(),revision=2 where id='f3401000-0000-4000-8000-000000000140'$$,'42501','Module action permission required','document view cannot edit a pending OCR draft');
select throws_ok($$select public.save_clinic_note_template('f3401000-0000-4000-8000-000000000010','workspace_synthetic','Synthetic','Synthetic','{"subjective":"","objective":"","assessment":"","plan":""}',true)$$,
 '42501','Module action permission required','direct template RPC requires records edit before validation or writes');
select throws_ok($$select public.customer_migration('f3401000-0000-4000-8000-000000000010','approve','{}')$$,
 '42501','Module action permission required','direct migration approve RPC requires import approve before validation or writes');
select throws_ok($$select public.customer_migration('f3401000-0000-4000-8000-000000000010','import','{}')$$,
 '42501','Module action permission required','direct migration import RPC requires import create before validation or writes');
select throws_ok($$select public.customer_migration('f3401000-0000-4000-8000-000000000010','rollback','{}')$$,
 '42501','Module action permission required','direct migration rollback RPC requires import delete before validation or writes');
select throws_ok($$select public.decide_purchase_order('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000020','reject','Synthetic reason')$$,'42501','Module action permission required','purchase decisions require approve at the RPC boundary');
select throws_ok($$select public.decide_vendor_bill('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000020','reject','Synthetic reason')$$,'42501','Module action permission required','vendor-bill decisions require approve at the RPC boundary');
select throws_ok($$select public.decide_quote_discount('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000020','approve','Synthetic note')$$,'42501','Module action permission required','discount decisions require approve at the RPC boundary');
select throws_ok($$select public.approve_expense_claim('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000050','Synthetic note')$$,'42501','Module action permission required','expense approval comments require approve at the RPC boundary');
select throws_ok($$select public.chat_revise_message('f3401000-0000-4000-8000-000000000081',0,'Refused edit',false)$$,
 '42501','Module action permission required','view-only chat cannot revise a message through its command');
select throws_ok($$select public.chat_set_typing('f3401000-0000-4000-8000-000000000080',true)$$,
 '42501','Module action permission required','view-only chat cannot write typing state');
select throws_ok($$insert into public.agent_definitions(org_id,user_id,name,icon) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','Refused agent','initial')$$,
 '42501','Module action permission required','view-only assistant cannot create a new studio definition');
select throws_ok($$select public.unsubscribe_marketing_contact('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000022')$$,
 '42501','Module action permission required','view-only client role cannot mutate shared marketing consent through an RPC');
select throws_ok($$select public.confirm_agent_memory('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000071')$$,
 '42501','Module action permission required','view-only role cannot confirm a memory proposal');
select throws_ok($$update public.notifications set read_at=now() where id='f3401000-0000-4000-8000-000000000044'$$,
 '42501','Module action permission required','direct notification receipt requires notification edit');
select throws_ok($$update public.ticket_notifications set read_at=now() where id='f3401000-0000-4000-8000-000000000043'$$,
 '42501','Module action permission required','direct ticket receipt requires ticket edit');
select throws_ok($$insert into public.saved_views(org_id,user_id,module,name) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','clients','Refused saved view')$$,
 '42501','Module action permission required','direct saved view insertion requires its module create');
select throws_ok($$update public.saved_views set name='Refused view edit' where id='f3401000-0000-4000-8000-000000000040'$$,
 '42501','Module action permission required','direct saved view update requires its module edit');
select throws_ok($$delete from public.saved_views where id='f3401000-0000-4000-8000-000000000040'$$,
 '42501','Module action permission required','direct saved view deletion requires its module delete');
select ok(not private.has_module_action('f3401000-0000-4000-8000-000000000099','clients','access'),'cross-workspace permission denied');
select ok(not private.has_module_action('f3401000-0000-4000-8000-000000000010','clients','unknown'),'unknown action denied');

reset role;
select set_config('request.jwt.claims','',true);
insert into public.role_permissions(role_key,permission_key) values('custom_340000000001','clients:create');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
set local role authenticated;
select throws_ok($$update public.clients set name='Refused create-only edit' where id='f3401000-0000-4000-8000-000000000020'$$,
 '42501','Module action permission required','create-only grant does not permit parent record edits');
select throws_ok($$delete from public.contacts where id='f3401000-0000-4000-8000-000000000021'$$,
 '42501','Module action permission required','create-only grant does not permit independent record deletion');
reset role;
select set_config('request.jwt.claims','',true);
delete from public.role_permissions where role_key='custom_340000000001' and permission_key='clients:create';
-- The test connection bypasses table grants to exercise narrow JWT permissions in the trigger.
insert into public.role_permissions(role_key,permission_key) values('custom_340000000001','import:approve');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
select lives_ok($$insert into public.customer_migration_batches(id,org_id,source,digest,profile,rows,approved_by) values('f3401000-0000-4000-8000-000000000150','f3401000-0000-4000-8000-000000000010','synthetic-narrow','synthetic-digest','{}','[]','f3401000-0000-4000-8000-000000000002')$$,'approval-only import grant can save a batch without create');
select set_config('request.jwt.claims','',true);
delete from public.role_permissions where role_key='custom_340000000001' and permission_key='import:approve';
insert into public.role_permissions(role_key,permission_key) values('custom_340000000001','import:create');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
select lives_ok($$update public.customer_migration_batches set state='imported',imported_at=now() where id='f3401000-0000-4000-8000-000000000150'$$,'create-only import grant can mark the batch imported without edit or approve');
select set_config('request.jwt.claims','',true);
delete from public.role_permissions where role_key='custom_340000000001' and permission_key='import:create';
insert into public.role_permissions(role_key,permission_key) values('custom_340000000001','import:delete');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
select lives_ok($$update public.customer_migration_batches set state='reverted',reverted_at=now() where id='f3401000-0000-4000-8000-000000000150'$$,'delete-only import grant can mark the batch reverted without edit');
delete from public.customer_migration_batches where id='f3401000-0000-4000-8000-000000000150';
select set_config('request.jwt.claims','',true);
delete from public.role_permissions where role_key='custom_340000000001' and permission_key='import:delete';
insert into public.roles(key,name_en,name_th,base_role,position,org_id)
 select 'custom_340000000002','Synthetic writer','ผู้เขียนทดสอบ','member',max(position)+1,'f3401000-0000-4000-8000-000000000010' from public.roles;
insert into public.role_permissions(role_key,permission_key)
 select 'custom_340000000002',key from public.permissions where key not like 'kb:%';
insert into public.user_roles(org_id,user_id,role_key) values
 ('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','custom_340000000002');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
set local role authenticated;
select ok(private.has_module_action('f3401000-0000-4000-8000-000000000010',split_part(key,':',1),split_part(key,':',2)),'custom union permits '||key)
 from public.permissions where key not like 'kb:%';
select is((select role::text from public.memberships where org_id='f3401000-0000-4000-8000-000000000010' and user_id='f3401000-0000-4000-8000-000000000002'),'member','action grants do not elevate the base role');
reset role;
select set_config('request.jwt.claims','',true);
delete from public.user_roles where org_id='f3401000-0000-4000-8000-000000000010' and user_id='f3401000-0000-4000-8000-000000000002' and role_key='custom_340000000002';
insert into public.role_permissions(role_key,permission_key) values
 ('custom_340000000001','clients:create'),('custom_340000000001','clients:edit'),('custom_340000000001','clients:delete'),('custom_340000000001','hr:approve'),('custom_340000000001','notifications:edit'),('custom_340000000001','tickets:edit'),('custom_340000000001','tickets:create'),('custom_340000000001','expenses:edit'),('custom_340000000001','assistant:create'),('custom_340000000001','chat:edit');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
set local role authenticated;
select throws_ok($$insert into public.time_entries(org_id,project_id,user_id,work_date,minutes,notes) select org_id,project_id,'f3401000-0000-4000-8000-000000000002','2026-11-13',30,'[TKT-'||ticket_number::text||'] Synthetic custom-only time' from public.tickets where id='f3401000-0000-4000-8000-000000000042'$$,
 '42501','Module action permission required','custom-only ticket role still needs destination timesheet create');
select lives_ok($$select public.chat_set_typing('f3401000-0000-4000-8000-000000000080',true)$$,'edit-only chat can start typing without create');
select lives_ok($$select public.chat_set_typing('f3401000-0000-4000-8000-000000000080',false)$$,'edit-only chat can clear typing without delete');
select lives_ok($$select public.chat_revise_message('f3401000-0000-4000-8000-000000000081',0,'Allowed edit',false)$$,'edit-only chat revision retains its generated history');
select throws_ok($$select public.chat_revise_message('f3401000-0000-4000-8000-000000000081',1,'',true)$$,
 '42501','Module action permission required','edit-only chat cannot soft-delete a message');
select lives_ok($$insert into public.agent_definitions(id,org_id,user_id,name,icon) values('f3401000-0000-4000-8000-000000000072','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','Allowed agent','initial')$$,'assistant create reaches studio definitions through the shared registry');
select throws_ok($$update public.agent_definitions set name='Refused agent edit' where id='f3401000-0000-4000-8000-000000000072'$$,
 '42501','Module action permission required','assistant create does not permit studio edits');
select lives_ok($$update public.agent_conversations set messages='[{"role":"user","content":"Synthetic first turn"}]'::jsonb,revision=1 where id='f3401000-0000-4000-8000-000000000070'$$,'assistant create permits the first append');
select lives_ok($$update public.agent_conversations set messages=messages||'[{"role":"assistant","content":"Synthetic reply"}]'::jsonb,revision=2 where id='f3401000-0000-4000-8000-000000000070'$$,'assistant create permits a second append preserving history');
select throws_ok($$update public.agent_conversations set messages='[{"role":"user","content":"Changed history"},{"role":"assistant","content":"Synthetic reply"},{"role":"user","content":"New turn"}]'::jsonb,revision=3 where id='f3401000-0000-4000-8000-000000000070'$$,
 '42501','Module action permission required','assistant create cannot rewrite earlier messages while appending');
select throws_ok($$update public.agent_conversations set messages='[{"role":"assistant","content":"Synthetic reply"}]'::jsonb,revision=3 where id='f3401000-0000-4000-8000-000000000070'$$,
 '42501','Module action permission required','assistant create cannot remove earlier messages');
select throws_ok($$update public.agent_conversations set title='Changed title',messages=messages||'[{"role":"user","content":"New turn"}]'::jsonb,revision=3 where id='f3401000-0000-4000-8000-000000000070'$$,
 '42501','Module action permission required','assistant create cannot change metadata while appending');
select throws_ok($$update public.agent_conversations set messages=messages||'[{"role":"user","content":"New turn"}]'::jsonb,revision=4 where id='f3401000-0000-4000-8000-000000000070'$$,
 '42501','Module action permission required','assistant append must advance exactly one revision');
select is((select revision from public.agent_conversations where id='f3401000-0000-4000-8000-000000000070'),2,'denied assistant writes leave history and revision unchanged');
select throws_ok($$select public.hr_transition_leave('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000030','approved')$$,
 'P0001','Only the assigned manager may decide leave','hr:approve alone cannot decide leave even for the assigned manager');
select is((select status from public.hr_leave_requests where id='f3401000-0000-4000-8000-000000000030'),'pending','the refused decisions leave the request pending');
reset role;
select set_config('request.jwt.claims','',true);
delete from public.role_permissions where role_key='custom_340000000001' and permission_key='hr:approve';
insert into public.role_permissions(role_key,permission_key) values('custom_340000000001','leave:approve');
delete from public.role_permissions where role_key='custom_340000000001' and permission_key='assistant:create';
insert into public.role_permissions(role_key,permission_key) values('custom_340000000001','assistant:approve');
delete from public.role_permissions where role_key='custom_340000000001' and permission_key='chat:edit';
insert into public.role_permissions(role_key,permission_key) values('custom_340000000001','chat:delete');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
set local role authenticated;
select lives_ok($$select public.chat_revise_message('f3401000-0000-4000-8000-000000000081',1,'',true)$$,'delete-only chat can soft-delete without an edit or create grant');
select ok((select deleted_at is not null from public.chat_messages where id='f3401000-0000-4000-8000-000000000081'),'soft-delete command persisted');
select ok(not private.has_module_action('f3401000-0000-4000-8000-000000000010','assistant','create'),'memory approver has no assistant create grant');
select ok(not private.has_module_action('f3401000-0000-4000-8000-000000000010','assistant','edit'),'memory approver has no assistant edit grant');
select lives_ok($$select public.confirm_agent_memory('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000071')$$,'approve-only role may confirm its own memory proposal');
select is((select content from public.agent_memories where id='f3401000-0000-4000-8000-000000000071'),'Synthetic memory proposal','confirmed memory persisted');
select ok((select confirmed_at is not null from public.agent_memory_proposals where id='f3401000-0000-4000-8000-000000000071'),'memory confirmation marked the proposal in the same transaction');
select ok(not private.has_module_action('f3401000-0000-4000-8000-000000000010','expenses','create'),'content editor has no expense create grant');
select ok(not private.has_module_action('f3401000-0000-4000-8000-000000000010','expenses','delete'),'content editor has no expense delete grant');
select lives_ok($$insert into public.expense_lines(id,org_id,claim_id,spent_on,description,amount_satang) values('f3401000-0000-4000-8000-000000000051','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000050','2026-11-13','Synthetic content line',100)$$,'edit-only grant permits adding document content');
select lives_ok($$delete from public.expense_lines where id='f3401000-0000-4000-8000-000000000051'$$,'edit-only grant permits removing draft document content');
select is((select count(*)::integer from public.expense_lines where id='f3401000-0000-4000-8000-000000000051'),0,'document content deletion persisted');
select is(public.unsubscribe_marketing_contact('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000022'),true,'client edit permits the scoped consent withdrawal command');
select lives_ok($$update public.notifications set read_at=now() where id='f3401000-0000-4000-8000-000000000044'$$,'notification edit permits direct receipt update');
select lives_ok($$update public.ticket_notifications set read_at=now() where id='f3401000-0000-4000-8000-000000000043'$$,'ticket edit permits direct receipt update');
select ok((select read_at is not null from public.notifications where ticket_notification_id='f3401000-0000-4000-8000-000000000043'),'the guarded receipt update still mirrors to the notification center');
select lives_ok($$insert into public.saved_views(org_id,user_id,module,name) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','clients','Allowed saved view')$$,'module create permits direct saved view insertion');
select lives_ok($$update public.saved_views set name='Allowed view edit' where id='f3401000-0000-4000-8000-000000000040'$$,'module edit permits direct saved view update');
select lives_ok($$delete from public.saved_views where id='f3401000-0000-4000-8000-000000000040'$$,'module delete permits direct saved view deletion');
select lives_ok($$insert into public.clients(org_id,name) values('f3401000-0000-4000-8000-000000000010','Allowed client')$$,'create grant permits direct insert');
select lives_ok($$update public.clients set name='Allowed edit' where id='f3401000-0000-4000-8000-000000000020'$$,'edit grant permits direct update');
select lives_ok($$delete from public.contacts where id='f3401000-0000-4000-8000-000000000021'$$,'delete grant permits direct delete allowed by base role');
select lives_ok($$select public.hr_transition_leave('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000030','approved')$$,'leave:approve permits the assigned manager approval without HR approval or an edit grant');
select is((select status from public.hr_leave_requests where id='f3401000-0000-4000-8000-000000000030'),'approved','approval RPC persisted its decision');

reset role;
select set_config('request.jwt.claims','',true);
insert into public.role_permissions(role_key,permission_key) values
 ('custom_340000000001','drive:edit'),('custom_340000000001','meetings:create'),('custom_340000000001','meetings:edit'),('custom_340000000001','appointments:edit'),
 ('custom_340000000001','expenses:create'),('custom_340000000001','documents:edit'),('custom_340000000001','crm_inbox:edit'),('custom_340000000001','company_games:edit'),('custom_340000000001','notes:edit');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
set local role authenticated;
select throws_ok($$update public.drive_folders set trashed_at=now() where id='f3401000-0000-4000-8000-000000000090'$$,'42501','Module action permission required','drive edit cannot trash a folder');
select throws_ok($$update public.drive_files set trashed_at=now() where id='f3401000-0000-4000-8000-000000000091'$$,'42501','Module action permission required','drive edit cannot trash a file');
select lives_ok($$update public.drive_folders set name='Edited synthetic folder' where id='f3401000-0000-4000-8000-000000000090'$$,'drive edit still permits metadata edits');
select lives_ok($$insert into public.drive_shares(id,org_id,file_id,user_id,permission,created_by) values('f3401000-0000-4000-8000-000000000095','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000091','f3401000-0000-4000-8000-000000000003','view','f3401000-0000-4000-8000-000000000002')$$,'drive edit permits an existing owner to add sharing without create');
select lives_ok($$delete from public.drive_shares where id='f3401000-0000-4000-8000-000000000095'$$,'drive edit permits an existing owner to revoke sharing without delete');
select throws_ok($$select public.decide_video_meeting_admission('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000092','f3401000-0000-4000-8000-000000000003','admitted')$$,'42501','Module action permission required','meeting create and edit cannot replace admission approval');
select is(public.request_video_meeting_admission('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000092'),'admitted','organizer self-admission still uses create rather than approve');
select lives_ok($$select public.update_video_meeting_presence('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000092','f3401000-0000-4000-8000-000000000133',true)$$,'meeting edit permits admitted self presence and expired-signal cleanup without delete');
select is((select count(*)::integer from public.video_meeting_signals where meeting_id='f3401000-0000-4000-8000-000000000092'),0,'presence cleanup removed only expired synthetic signals');
reset role;
select set_config('request.jwt.claims','',true);
delete from public.role_permissions where role_key='custom_340000000001' and permission_key='meetings:create';
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
set local role authenticated;
select ok(not private.has_module_action('f3401000-0000-4000-8000-000000000010','meetings','create'),'admitted presence editor has no meeting create grant');
select ok(not private.has_module_action('f3401000-0000-4000-8000-000000000010','meetings','delete'),'admitted presence editor has no meeting delete grant');
select ok(private.has_module_action('f3401000-0000-4000-8000-000000000010','meetings','edit'),'admitted presence editor retains only its edit grant');
select lives_ok($$select public.update_video_meeting_presence('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000092','f3401000-0000-4000-8000-000000000133',true)$$,'edit-only admitted actor can upsert self presence without create or delete');
reset role;
select set_config('request.jwt.claims','',true);
insert into public.role_permissions(role_key,permission_key) values('custom_340000000001','meetings:create');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
set local role authenticated;
select throws_ok($$select public.clinic_appointment_command('f3401000-0000-4000-8000-000000000010','cancel','{"id":"f3401000-0000-4000-8000-000000000094"}')$$,'42501','Module action permission required','appointment edit cannot cancel a booking');
select throws_ok($$select public.clinic_appointment_command('f3401000-0000-4000-8000-000000000010','remove_waitlist','{"id":"f3401000-0000-4000-8000-000000000112"}')$$,'42501','Module action permission required','appointment edit cannot remove a waiting-list entry');
select throws_ok($$select public.clinic_appointment_command('f3401000-0000-4000-8000-000000000010','join_waitlist','{"client_id":"f3401000-0000-4000-8000-000000000020","service_id":"f3401000-0000-4000-8000-000000000093"}')$$,'42501','Module action permission required','appointment edit cannot add a waiting-list entry');
select throws_ok($$select public.confirm_ocr_document('f3401000-0000-4000-8000-000000000010',pg_temp.permission_ocr_document(),pg_temp.permission_ocr_attachment())$$,'42501','Module action permission required','destination create without document approve cannot confirm reviewed OCR');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
select lives_ok($$select public.register_mobile_push('f3401000-0000-4000-8000-000000000010',repeat('ab',32),'th')$$,'notification edit permits explicit mobile delivery enrollment');
select is(public.refresh_mobile_push('f3401000-0000-4000-8000-000000000010',repeat('cd',32),'en'),true,'notification edit permits current-session credential refresh');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
select lives_ok($$insert into public.notification_preferences(org_id,user_id,event,in_app) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','ticket_assigned',false) on conflict(org_id,user_id,event) do update set in_app=excluded.in_app$$,'notification edit permits the first preference insert');
select lives_ok($$update public.ocr_review_queue set draft=pg_temp.permission_queue_draft(),status='pending',revision=2 where id='f3401000-0000-4000-8000-000000000140'$$,'document edit can save a pending OCR draft');
select throws_ok($$update public.ocr_review_queue set draft=pg_temp.permission_queue_draft(),status='reviewed',revision=3 where id='f3401000-0000-4000-8000-000000000140'$$,'42501','Module action permission required','document edit cannot mark an OCR review approved');
select throws_ok($$update public.ocr_review_queue set status='discarded',revision=3 where id='f3401000-0000-4000-8000-000000000140'$$,'42501','Module action permission required','document edit cannot discard retained OCR evidence');
select lives_ok($$insert into public.ocr_vendor_templates(org_id,created_by,vendor_key,vendor) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','synthetic-vendor','Synthetic vendor') on conflict(org_id,created_by,vendor_key) do update set vendor=excluded.vendor$$,'document edit permits vendor-template upsert without create');
select lives_ok($$select public.inbox_command('f3401000-0000-4000-8000-000000000010','quick_reply','{"title":"Synthetic quick reply","body":"Synthetic response"}')$$,'inbox edit permits quick reply upsert without create');
select lives_ok($$select public.company_arcade_command('f3401000-0000-4000-8000-000000000010','{"operation":"opt_out","hidden":true}')$$,'company game edit permits the first privacy preference insert');
select lives_ok($$update public.knowledge_notes set body='Edited note' where id='f3401000-0000-4000-8000-000000000110'$$,'notes edit changes the existing note');
select lives_ok($$delete from public.knowledge_note_links where source_note_id='f3401000-0000-4000-8000-000000000110'$$,'notes edit permits deleting old derived links without delete');
select lives_ok($$insert into public.knowledge_note_links(org_id,source_note_id,target_kind,target_ref,display_label) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000110','note','synthetic-edited-target','Edited target')$$,'notes edit permits rebuilding derived links without create');
select lives_ok($$update public.activities set record_type='client',record_id='f3401000-0000-4000-8000-000000000020' where id='f3401000-0000-4000-8000-000000000096'$$,'destination edit permits linking an originally shared activity');
select lives_ok($$update public.activities set record_type=null,record_id=null,client_id=null,deal_id=null where id='f3401000-0000-4000-8000-000000000096'$$,'source edit permits unlinking a client activity');
reset role;
select set_config('request.jwt.claims','',true);
delete from public.role_permissions where role_key='custom_340000000001' and permission_key in('drive:edit','meetings:create','meetings:edit','appointments:edit','notification_preferences:edit','notifications:edit','documents:edit','crm_inbox:edit','company_games:edit','notes:edit');
insert into public.role_permissions(role_key,permission_key) values
 ('custom_340000000001','drive:delete'),('custom_340000000001','meetings:approve'),('custom_340000000001','appointments:delete'),('custom_340000000001','documents:approve'),
 ('custom_340000000001','notifications:create'),('custom_340000000001','documents:create'),('custom_340000000001','crm_inbox:create'),('custom_340000000001','company_games:create'),('custom_340000000001','notes:create');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
set local role authenticated;
select throws_ok($$update public.drive_files set trashed_at=now(),name='Refused rename' where id='f3401000-0000-4000-8000-000000000091'$$,'42501','Module action permission required','drive delete cannot piggyback a metadata edit');
select lives_ok($$update public.drive_files set trashed_at=now() where id='f3401000-0000-4000-8000-000000000091'$$,'drive delete alone can trash a file');
select lives_ok($$update public.drive_folders set trashed_at=now() where id='f3401000-0000-4000-8000-000000000090'$$,'drive delete alone can trash a folder');
select throws_ok($$update public.drive_folders set trashed_at=null where id='f3401000-0000-4000-8000-000000000090'$$,'42501','Module action permission required','drive restoration still needs edit');
select lives_ok($$select public.decide_video_meeting_admission('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000092','f3401000-0000-4000-8000-000000000003','admitted')$$,'approve-only host can admit a waiting participant');
select lives_ok($$select public.decide_video_meeting_admission('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000092','f3401000-0000-4000-8000-000000000003','admitted')$$,'approval retry does not require edit');
select lives_ok($$select public.decide_video_meeting_admission('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000092','f3401000-0000-4000-8000-000000000001','denied')$$,'approve-only host can insert a denied participant decision');
select throws_ok($$select public.update_video_meeting_presence('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000092','f3401000-0000-4000-8000-000000000133',true)$$,'42501','Module action permission required','meeting approve does not grant presence edit');
select lives_ok($$select public.clinic_appointment_command('f3401000-0000-4000-8000-000000000010','cancel','{"id":"f3401000-0000-4000-8000-000000000094"}')$$,'appointment delete alone cancels a booking and its queued reminder');
select lives_ok($$select public.clinic_appointment_command('f3401000-0000-4000-8000-000000000010','remove_waitlist','{"id":"f3401000-0000-4000-8000-000000000112"}')$$,'appointment delete alone removes a waiting-list entry');
select lives_ok($$select public.confirm_ocr_document('f3401000-0000-4000-8000-000000000010',pg_temp.permission_ocr_document(),pg_temp.permission_ocr_attachment())$$,'document approve plus destination create confirms OCR provenance');
select is((select count(*)::integer from public.ocr_documents where id='f3401000-0000-4000-8000-000000000100'),1,'approved OCR confirmation persisted');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
select lives_ok($$select public.clear_session_mobile_push()$$,'session delivery opt-out remains available without notification edit');
select is(public.mobile_push_registered('f3401000-0000-4000-8000-000000000010'),false,'session opt-out removes the current enrollment');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
select throws_ok($$insert into public.notification_preferences(org_id,user_id,event,in_app) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','ticket_assigned',true) on conflict(org_id,user_id,event) do update set in_app=excluded.in_app$$,'42501','Module action permission required','notification create cannot change preferences');
select lives_ok($$update public.ocr_review_queue set draft=pg_temp.permission_queue_draft(),status='reviewed',revision=3 where id='f3401000-0000-4000-8000-000000000140'$$,'document approve can finish an existing OCR review without edit');
select lives_ok($$insert into public.ocr_vendor_templates(org_id,created_by,vendor_key,vendor) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','synthetic-created-vendor','Synthetic created vendor')$$,'document create can add a new personal template');
select throws_ok($$insert into public.ocr_vendor_templates(org_id,created_by,vendor_key,vendor) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000002','synthetic-vendor','Changed vendor') on conflict(org_id,created_by,vendor_key) do update set vendor=excluded.vendor$$,'42501','Module action permission required','document create cannot change vendor templates');
select throws_ok($$select public.inbox_command('f3401000-0000-4000-8000-000000000010','quick_reply','{"title":"Synthetic quick reply","body":"Refused edit"}')$$,'42501','Module action permission required','inbox create cannot change quick replies');
select throws_ok($$select public.company_arcade_command('f3401000-0000-4000-8000-000000000010','{"operation":"opt_out","hidden":false}')$$,'42501','Module action permission required','company game create cannot change privacy preferences');
select lives_ok($$delete from public.knowledge_note_links where source_note_id='f3401000-0000-4000-8000-000000000110'$$,'notes create may clear derived links for an append operation');
select lives_ok($$insert into public.knowledge_note_links(org_id,source_note_id,target_kind,target_ref,display_label) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000110','note','synthetic-appended-target','Appended target')$$,'notes create may rebuild derived links for an append operation');
select lives_ok($$update public.knowledge_notes set updated_by='f3401000-0000-4000-8000-000000000002' where id='f3401000-0000-4000-8000-000000000111'$$,'notes create can touch daily-log authorship metadata without changing content');
select is((select title from public.knowledge_notes where id='f3401000-0000-4000-8000-000000000111'),'Synthetic daily note','create-only daily metadata touch leaves content intact');
select throws_ok($$update public.knowledge_notes set body='Refused create-only rewrite' where id='f3401000-0000-4000-8000-000000000110'$$,'42501','Module action permission required','derived link creation does not grant parent note edit');
reset role;
select set_config('request.jwt.claims','',true);
insert into public.role_permissions(role_key,permission_key) values('custom_340000000001','documents:delete');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
set local role authenticated;
select lives_ok($$update public.ocr_review_queue set status='discarded',revision=4 where id='f3401000-0000-4000-8000-000000000140'$$,'document delete can tombstone reviewed OCR evidence without edit');
select lives_ok($$delete from public.ocr_vendor_templates where vendor_key='synthetic-created-vendor'$$,'document delete can remove a personal template without edit');
reset role;
select set_config('request.jwt.claims','',true);
insert into public.roles(key,name_en,name_th,base_role,position,org_id)
 select 'custom_340000000003','Synthetic meeting creator','ผู้สร้างประชุมทดสอบ','member',max(position)+1,'f3401000-0000-4000-8000-000000000010' from public.roles;
insert into public.role_permissions(role_key,permission_key) values('custom_340000000003','meetings:access'),('custom_340000000003','meetings:create');
delete from public.user_roles where org_id='f3401000-0000-4000-8000-000000000010' and user_id='f3401000-0000-4000-8000-000000000003';
insert into public.user_roles(org_id,user_id,role_key) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000003','custom_340000000003');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000003","aal":"aal2"}',true);
set local role authenticated;
select ok(not private.has_module_action('f3401000-0000-4000-8000-000000000010','calendar','access'),'meeting creator has no calendar access');
select lives_ok($$insert into public.activities(id,org_id,owner,type,body) values('f3401000-0000-4000-8000-000000000097','f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000003','note','Own shared meeting activity')$$,'meeting creator can create an unlinked shared activity');
select is((select count(*)::integer from public.activities where id='f3401000-0000-4000-8000-000000000097'),1,'shared activities retain their existing readable scope');
select lives_ok($$update public.activities set body='Updated shared meeting activity' where id='f3401000-0000-4000-8000-000000000097'$$,'unlinked shared activity updates retain their existing member contract');
select is((select count(*)::integer from public.activities where id='f3401000-0000-4000-8000-000000000098'),0,'linked client activities remain hidden without client access');
select throws_ok($$insert into public.activities(org_id,owner,type,body,record_type,record_id) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000003','note','Refused linked activity','client','f3401000-0000-4000-8000-000000000020')$$,'42501','Module action permission required','shared activity access does not grant client-linked activity writes');
select throws_ok($$update public.activities set record_type='client',record_id='f3401000-0000-4000-8000-000000000020' where id='f3401000-0000-4000-8000-000000000097'$$,'42501','Module action permission required','linking a shared activity still requires its destination edit');
select lives_ok($$delete from public.activities where id='f3401000-0000-4000-8000-000000000097'$$,'unlinked shared activity deletion retains its original member contract');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);

reset role;
select set_config('request.jwt.claims','',true);
delete from public.role_permissions where role_key='custom_340000000001' and permission_key='clients:access';
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000002","session_id":"f3401000-0000-4000-8000-000000000134","aal":"aal2"}',true);
set local role authenticated;
select ok(not private.has_module_action('f3401000-0000-4000-8000-000000000010','clients','create'),'action grant without view access is ineffective');
select is((select count(*)::integer from public.clients where id='f3401000-0000-4000-8000-000000000020'),0,'direct reads enforce view access');

select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000001","aal":"aal2"}',true);
select throws_ok($$select public.save_custom_role('f3401000-0000-4000-8000-000000000010',null,'Invalid matrix','ทดสอบ',array['clients:create'])$$,
 'P0001','Choose known module permissions with view access','role management refuses action without view');
select lives_ok($$select public.save_custom_role('f3401000-0000-4000-8000-000000000010','custom_340000000001','Synthetic editor','ผู้แก้ไขทดสอบ',array['clients:access','clients:create','clients:edit'])$$,
 'owner saves action-level permissions');
select throws_ok($$update public.roles set name_en='Refused built-in rename' where key='owner'$$,
 '42501',null,'authenticated owner still cannot write the role catalog directly');

reset role;
select set_config('request.jwt.claims','',true);
delete from public.user_roles where org_id='f3401000-0000-4000-8000-000000000010' and user_id='f3401000-0000-4000-8000-000000000003';
insert into public.user_roles(org_id,user_id,role_key) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000003','hr');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000003","aal":"aal2"}',true);
set local role authenticated;
select ok(not private.has_module_action('f3401000-0000-4000-8000-000000000010','projects','access'),'built-in HR still has no projects module gate');
select is((select count(*)::integer from public.projects where id='f3401000-0000-4000-8000-000000000041'),0,'existing module policies keep HR project reads closed');
select ok(not private.has_module_action('f3401000-0000-4000-8000-000000000010','projects','create'),'shared reads do not grant project writes');

reset role;
select set_config('request.jwt.claims','',true);
delete from public.user_roles where org_id='f3401000-0000-4000-8000-000000000010' and user_id='f3401000-0000-4000-8000-000000000003';
insert into public.user_roles(org_id,user_id,role_key) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000003','sales');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3401000-0000-4000-8000-000000000003","aal":"aal2"}',true);
set local role authenticated;
select ok(not private.has_module_action('f3401000-0000-4000-8000-000000000010','timesheets','create'),'sales has no ordinary timesheet create grant');
select throws_ok($$insert into public.time_entries(id,org_id,project_id,user_id,work_date,minutes,notes) select 'f3401000-0000-4000-8000-000000000060',org_id,project_id,'f3401000-0000-4000-8000-000000000003','2026-11-13',30,'[TKT-'||ticket_number::text||'] Synthetic ticket time' from public.tickets where id='f3401000-0000-4000-8000-000000000042'$$,'42501','Module action permission required','built-in ticket writer also needs destination timesheet permission');
select is((select count(*)::integer from public.time_entries where id='f3401000-0000-4000-8000-000000000060'),0,'denied cross-module time row was not persisted');
select throws_ok($$insert into public.time_entries(org_id,project_id,user_id,work_date,minutes,notes) values('f3401000-0000-4000-8000-000000000010','f3401000-0000-4000-8000-000000000041','f3401000-0000-4000-8000-000000000003','2026-11-13',30,'Unlinked time')$$,
 '42501','Module action permission required','missing destination permission also denies unrelated time rows');

select * from finish();
rollback;
