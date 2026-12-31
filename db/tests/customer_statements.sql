begin;
create function pg_temp.sid(n integer) returns uuid language sql immutable as $$
  select ('30300000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.check_statement(ok boolean, label text) returns void language plpgsql as $$
begin if ok is distinct from true then raise exception 'FAILED: %', label; end if; end;
$$;
create function pg_temp.statement_reject(statement text) returns void language plpgsql as $$
begin
  begin execute statement;
  exception when insufficient_privilege then return;
  end;
  raise exception 'Expected permission refusal';
end;
$$;
insert into auth.users(id) select pg_temp.sid(n) from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.sid(10),'Synthetic statements A','synthetic-statements-a'),
  (pg_temp.sid(11),'Synthetic statements B','synthetic-statements-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.sid(10),pg_temp.sid(1),'owner'), (pg_temp.sid(10),pg_temp.sid(2),'accountant'),
  (pg_temp.sid(10),pg_temp.sid(3),'member'), (pg_temp.sid(11),pg_temp.sid(4),'owner');
insert into public.clients(id,org_id,name) values
  (pg_temp.sid(20),pg_temp.sid(10),'Synthetic buyer A'), (pg_temp.sid(21),pg_temp.sid(11),'Synthetic buyer B');
insert into public.contacts(org_id,client_id,name,email) values
  (pg_temp.sid(10),pg_temp.sid(20),'Synthetic contact','synthetic' || chr(64) || 'example.invalid');
insert into public.invoices(id,org_id,client_id,number,due_date)
select pg_temp.sid(n),pg_temp.sid(10),pg_temp.sid(20),'SYN-'||n,
  case n when 31 then (now() at time zone 'Asia/Bangkok')::date+3
    when 32 then (now() at time zone 'Asia/Bangkok')::date-7
    when 33 then null else (now() at time zone 'Asia/Bangkok')::date end
from generate_series(30,35) n;
insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang)
select pg_temp.sid(10),pg_temp.sid(n),'Synthetic service',10000 from generate_series(30,35) n;
set local role authenticated;
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.sid(1),'role','authenticated','aal','aal2')::text,true);
select public.update_business_profile(pg_temp.sid(10),'Synthetic seller','Synthetic address',null,'not_registered');
select public.issue_invoice(pg_temp.sid(10),id,version,pg_temp.sid(100+n))
from generate_series(30,35) n join public.invoices on id=pg_temp.sid(n) where n<>34;
select public.upsert_payment_reminder_settings(pg_temp.sid(10),true,true,3,true,true,7,'th');
insert into public.clients(id,org_id,name) values (pg_temp.sid(22),pg_temp.sid(10),'Synthetic invalid-contact buyer');
insert into public.contacts(org_id,client_id,name,email,created_at) values
  (pg_temp.sid(10),pg_temp.sid(22),'Synthetic invalid contact','synthetic'||chr(64)||'example.invalid trailing-junk',now()),
  (pg_temp.sid(10),pg_temp.sid(22),'Synthetic overlong contact',repeat('x',321)||chr(64)||'example.invalid',now()),
  (pg_temp.sid(10),pg_temp.sid(22),'Synthetic backslash contact','bad'||chr(92)||'name'||chr(64)||'example.invalid',now()),
  (pg_temp.sid(10),pg_temp.sid(20),'Synthetic invalid older contact','invalid-address',now()-interval '1 day');
insert into public.invoices(id,org_id,client_id,number,due_date)
select replace(pg_temp.sid(n)::text,'30300000','30200000')::uuid,pg_temp.sid(10),pg_temp.sid(22),'SYN-INVALID-'||n,(now() at time zone 'Asia/Bangkok')::date
from generate_series(1000,1100) n;
insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang)
select pg_temp.sid(10),replace(pg_temp.sid(n)::text,'30300000','30200000')::uuid,'Synthetic invalid-contact service',10000 from generate_series(1000,1100) n;
select public.issue_invoice(pg_temp.sid(10),i.id,i.version,pg_temp.sid(2000+n))
from generate_series(1000,1100) n join public.invoices i on i.id=replace(pg_temp.sid(n)::text,'30300000','30200000')::uuid;

select public.submit_internal_payment_claim(pg_temp.sid(10),pg_temp.sid(30),3000,'Synthetic receipt',pg_temp.sid(50));
select public.review_payment_claim_with_evidence(pg_temp.sid(10),(select id from public.payment_claims where invoice_id=pg_temp.sid(30)),3000,'Synthetic evidence',pg_temp.sid(51),'verified',(now() at time zone 'Asia/Bangkok')::date,'transfer');
select public.issue_credit_note(pg_temp.sid(10),pg_temp.sid(30),jsonb_build_array(jsonb_build_object('invoice_item_id',(select id from public.invoice_items where invoice_id=pg_temp.sid(30)),'amount_satang',1000)),'Synthetic correction',pg_temp.sid(52));
select public.issue_credit_note(pg_temp.sid(10),pg_temp.sid(35),jsonb_build_array(jsonb_build_object('invoice_item_id',(select id from public.invoice_items where invoice_id=pg_temp.sid(35)),'amount_satang',10000)),'Synthetic settlement',pg_temp.sid(53));
select pg_temp.check_statement((select (r->>'outstandingSatang')::bigint=6000 and (r->>'paidSatang')::bigint=3000 and (r->>'creditedSatang')::bigint=1000 from jsonb_array_elements(public.customer_statement(pg_temp.sid(10),pg_temp.sid(20))->'invoices') r where r->>'id'=pg_temp.sid(30)::text),'statement reconciles verified allocations and credits');
select pg_temp.check_statement(jsonb_array_length(public.customer_statement(pg_temp.sid(10),pg_temp.sid(20))->'invoices')=4,'statement excludes drafts and settled invoices');
select public.reverse_payment(pg_temp.sid(10),(select id from public.payments where invoice_id=pg_temp.sid(30) and amount_satang>0),'Synthetic reversal',(now() at time zone 'Asia/Bangkok')::date,pg_temp.sid(54));
select pg_temp.check_statement((select (r->>'outstandingSatang')::bigint=9000 from jsonb_array_elements(public.customer_statement(pg_temp.sid(10),pg_temp.sid(20))->'invoices') r where r->>'id'=pg_temp.sid(30)::text),'statement includes signed reversal allocations');
select pg_temp.check_statement(public.customer_statement(pg_temp.sid(10),pg_temp.sid(21)) is null,'foreign customer is not found');
select pg_temp.check_statement(not has_function_privilege('authenticated','public.claim_payment_reminder_delivery(uuid,uuid,text,text,text,date,integer)','execute'),'interactive users cannot claim deliveries');
select pg_temp.check_statement(not has_function_privilege('anon','public.customer_statement(uuid,uuid)','execute'),'anonymous statements refused');
select pg_temp.check_statement(not has_table_privilege('authenticated','public.payment_reminder_settings','UPDATE'),'direct settings writes refused');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.sid(2),'role','authenticated','aal','aal2')::text,true);
select pg_temp.check_statement(public.customer_statement(pg_temp.sid(10),pg_temp.sid(20)) is not null,'accountant can read statement');
select public.upsert_customer_reminder_preference(pg_temp.sid(10),pg_temp.sid(20),false,false,null,'en');
select pg_temp.statement_reject($$select public.upsert_payment_reminder_settings(pg_temp.sid(10),true,true,3,true,true,7,'en')$$);
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.sid(3),'role','authenticated','aal','aal2')::text,true);
select pg_temp.statement_reject($$select public.customer_statement(pg_temp.sid(10),pg_temp.sid(20))$$);
select pg_temp.statement_reject($$select public.upsert_customer_reminder_preference(pg_temp.sid(10),pg_temp.sid(20),true,false)$$);
select pg_temp.check_statement((select count(*)=0 from public.customer_reminder_preferences),'member cannot read preference data');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.sid(4),'role','authenticated','aal','aal2')::text,true);
select pg_temp.statement_reject($$select public.customer_statement(pg_temp.sid(10),pg_temp.sid(20))$$);
select pg_temp.statement_reject($$select public.upsert_customer_reminder_preference(pg_temp.sid(10),pg_temp.sid(20),true,false)$$);
reset role;
set local role service_role;
select pg_temp.check_statement(jsonb_array_length(public.payment_reminder_candidates(pg_temp.sid(10)))=3,'101 earlier invalid-contact invoices cannot starve the three valid stage dates');
select pg_temp.check_statement((public.payment_reminder_candidates(pg_temp.sid(10))->0->>'lang')='en','customer language overrides schedule default');
select pg_temp.check_statement(jsonb_array_length(public.payment_reminder_candidates(pg_temp.sid(11)))=0,'disabled foreign workspace has no candidates');
select pg_temp.check_statement(not (public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(30),'overdue','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)->>'claimed')::boolean,'wrong stage date cannot claim');
select set_config('test.statement_claim',public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(30),'on_due','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)::text,true);
select pg_temp.check_statement((current_setting('test.statement_claim')::jsonb->>'claimed')::boolean,'first claim wins');
select pg_temp.check_statement(not (public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(30),'on_due','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)->>'claimed')::boolean,'second concurrent-style claim loses');
select pg_temp.check_statement(not public.finish_payment_reminder_delivery((current_setting('test.statement_claim')::jsonb->>'deliveryId')::uuid,pg_temp.sid(99)),'wrong token cannot finish');
select public.finish_payment_reminder_delivery((current_setting('test.statement_claim')::jsonb->>'deliveryId')::uuid,(current_setting('test.statement_claim')::jsonb->>'leaseToken')::uuid,'synthetic-provider-id');
select pg_temp.check_statement(not (public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(30),'on_due','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)->>'claimed')::boolean,'sent stage cannot be reclaimed');
select set_config('test.statement_claim',public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(31),'before_due','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)::text,true);
select public.finish_payment_reminder_delivery((current_setting('test.statement_claim')::jsonb->>'deliveryId')::uuid,(current_setting('test.statement_claim')::jsonb->>'leaseToken')::uuid,null,'Synthetic uncertain provider outcome');
select pg_temp.check_statement(not (public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(31),'before_due','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)->>'claimed')::boolean,'failed stage cannot be reclaimed');
reset role;
update public.payment_reminder_deliveries set lease_until=now()-interval '1 day' where invoice_id=pg_temp.sid(31);
set local role authenticated;
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.sid(1),'role','authenticated','aal','aal2')::text,true);
select public.upsert_customer_reminder_preference(pg_temp.sid(10),pg_temp.sid(20),true,false,null,'th');
set local role service_role;
select pg_temp.check_statement(jsonb_array_length(public.payment_reminder_candidates(pg_temp.sid(10)))=0,'opt out suppresses remaining stage');
select pg_temp.check_statement(not (public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(32),'overdue','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)->>'claimed')::boolean,'claim rechecks opt out');
set local role authenticated;
select public.upsert_customer_reminder_preference(pg_temp.sid(10),pg_temp.sid(20),false,true,null,null);
set local role service_role;
select pg_temp.check_statement(jsonb_array_length(public.payment_reminder_candidates(pg_temp.sid(10)))=0,'indefinite pause suppresses');
set local role authenticated;
select public.upsert_customer_reminder_preference(pg_temp.sid(10),pg_temp.sid(20),false,true,(now() at time zone 'Asia/Bangkok')::date,null);
set local role service_role;
select pg_temp.check_statement(jsonb_array_length(public.payment_reminder_candidates(pg_temp.sid(10)))=0,'pause through today is inclusive');
set local role authenticated;
select public.upsert_customer_reminder_preference(pg_temp.sid(10),pg_temp.sid(20),false,true,(now() at time zone 'Asia/Bangkok')::date-1,'en');
set local role service_role;
select pg_temp.check_statement(jsonb_array_length(public.payment_reminder_candidates(pg_temp.sid(10)))=1,'expired dated pause resumes unattempted stage');
select pg_temp.check_statement(not (public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(31),'before_due','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)->>'claimed')::boolean,'expired failed stage never retries');
select set_config('test.statement_claim',public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(32),'overdue','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)::text,true);
reset role;
update public.payment_reminder_deliveries set lease_until=now()-interval '1 day',first_attempt_at=null where invoice_id=pg_temp.sid(32);
set local role service_role;
select pg_temp.check_statement(not (public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(32),'overdue','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)->>'claimed')::boolean,'expired uncertain claim never retries');
reset role;

set local session_replication_role=replica;
update public.invoices set issue_date=(now() at time zone 'Asia/Bangkok')::date-40 where id in (pg_temp.sid(30),pg_temp.sid(35));
update public.payments set paid_at=((now() at time zone 'Asia/Bangkok')::date-case when amount_satang>0 then 20 else 3 end+time '12:00') at time zone 'Asia/Bangkok'
  where invoice_id=pg_temp.sid(30);
update public.payment_allocations a set created_at=p.paid_at from public.payments p where p.id=a.payment_id and a.invoice_id=pg_temp.sid(30);
update public.credit_notes set issue_date=(now() at time zone 'Asia/Bangkok')::date-5 where invoice_id in (pg_temp.sid(30),pg_temp.sid(35));
set local session_replication_role=origin;
set local role authenticated;
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.sid(1),'role','authenticated','aal','aal2')::text,true);
select pg_temp.check_statement((select (r->>'outstandingSatang')::bigint=7000 and (r->>'creditedSatang')::bigint=0 from jsonb_array_elements(public.customer_statement(pg_temp.sid(10),pg_temp.sid(20),(now() at time zone 'Asia/Bangkok')::date-10)->'invoices') r where r->>'id'=pg_temp.sid(30)::text),'historical balance excludes later credit and reversal');
select pg_temp.check_statement((select (r->>'outstandingSatang')::bigint=6000 from jsonb_array_elements(public.customer_statement(pg_temp.sid(10),pg_temp.sid(20),(now() at time zone 'Asia/Bangkok')::date-4)->'invoices') r where r->>'id'=pg_temp.sid(30)::text),'historical balance includes credit before later reversal');
select pg_temp.check_statement((select (r->>'outstandingSatang')::bigint=10000 from jsonb_array_elements(public.customer_statement(pg_temp.sid(10),pg_temp.sid(20),(now() at time zone 'Asia/Bangkok')::date-10)->'invoices') r where r->>'id'=pg_temp.sid(35)::text),'currently settled invoice reappears before its credit date');
select pg_temp.check_statement(jsonb_array_length(public.customer_statement(pg_temp.sid(10),pg_temp.sid(20),(now() at time zone 'Asia/Bangkok')::date-50)->'invoices')=0,'future-issued invoices excluded from historical statement');
reset role;
set local session_replication_role=replica;
update public.payment_allocations set created_at=now() where invoice_id=pg_temp.sid(30) and amount_satang>0;
set local session_replication_role=origin;
set local role authenticated;
select pg_temp.check_statement((select (r->>'outstandingSatang')::bigint=10000 from jsonb_array_elements(public.customer_statement(pg_temp.sid(10),pg_temp.sid(20),(now() at time zone 'Asia/Bangkok')::date-10)->'invoices') r where r->>'id'=pg_temp.sid(30)::text),'late allocation of old receipt cannot backdate historical balance');
select pg_temp.check_statement(not has_function_privilege('anon','public.customer_statement(uuid,uuid,date)','execute'),'anonymous historical statement denied');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.sid(3),'role','authenticated','aal','aal2')::text,true);
select pg_temp.statement_reject($$select public.customer_statement(pg_temp.sid(10),pg_temp.sid(20),current_date-10)$$);
select pg_temp.statement_reject($$select public.reconcile_payment_reminder_delivery(pg_temp.sid(10),gen_random_uuid(),'sent','SYNTHETIC-EVIDENCE')$$);
select pg_temp.check_statement(not has_column_privilege('authenticated','public.payment_reminder_deliveries','payload','SELECT'),'frozen email and bearer links hidden from interactive reads');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.sid(1),'role','authenticated','aal','aal2')::text,true);
insert into public.invoices(id,org_id,client_id,number,due_date) values(pg_temp.sid(36),pg_temp.sid(10),pg_temp.sid(20),'SYN-CATCHUP',(now() at time zone 'Asia/Bangkok')::date-20);
insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang) values(pg_temp.sid(10),pg_temp.sid(36),'Synthetic catch-up service',10000);
select public.issue_invoice(pg_temp.sid(10),id,version,pg_temp.sid(136)) from public.invoices where id=pg_temp.sid(36);
select public.upsert_customer_reminder_preference(pg_temp.sid(10),pg_temp.sid(20),false,false,null,'en');
reset role;
update public.payment_reminder_deliveries set first_attempt_at=null where invoice_id=pg_temp.sid(32);
set local role service_role;
select pg_temp.check_statement((select count(*)=1 and min(r->>'stage')='overdue' and min((r->>'scheduledFor')::date)=(now() at time zone 'Asia/Bangkok')::date-13 from jsonb_array_elements(public.payment_reminder_candidates(pg_temp.sid(10))) r where r->>'invoiceId'=pg_temp.sid(36)::text),'missed schedules catch up latest stage only and retain original date');
select pg_temp.check_statement(not (public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(36),'on_due','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date-20)->>'claimed')::boolean,'superseded missed stage cannot send');
select pg_temp.check_statement(not (public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(32),'overdue','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)->>'claimed')::boolean,'legacy ambiguous claim has no automatic recovery');
reset role;
update public.payment_reminder_deliveries set next_attempt_at=now()-interval '1 minute' where invoice_id=pg_temp.sid(31);
set local role service_role;
select set_config('test.retry_claim',public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(31),'before_due','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)::text,true);
select pg_temp.check_statement((current_setting('test.retry_claim')::jsonb->>'claimed')::boolean,'retry after backoff can claim within safe window');
select pg_temp.check_statement(not (public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(31),'before_due','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)->>'claimed')::boolean,'concurrent retry claim loses');
select pg_temp.check_statement(public.prepare_payment_reminder_delivery((current_setting('test.retry_claim')::jsonb->>'deliveryId')::uuid,(current_setting('test.retry_claim')::jsonb->>'leaseToken')::uuid,'{"from":"Synthetic sender","subject":"Synthetic subject","html":"Synthetic frozen body"}'::jsonb)->'payload'->>'html'='Synthetic frozen body','payload persisted before provider send');
reset role;
set local role authenticated;
select pg_temp.check_statement(not public.reconcile_payment_reminder_delivery(pg_temp.sid(10),(current_setting('test.retry_claim')::jsonb->>'deliveryId')::uuid,'sent','SYNTHETIC-EVIDENCE'),'active worker cannot be reconciled');
set local role service_role;
select public.finish_payment_reminder_delivery((current_setting('test.retry_claim')::jsonb->>'deliveryId')::uuid,(current_setting('test.retry_claim')::jsonb->>'leaseToken')::uuid,null,'Synthetic ambiguous response');
select pg_temp.check_statement(not (public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(31),'before_due','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)->>'claimed')::boolean,'retry backoff enforced');
reset role;
update public.payment_reminder_deliveries set next_attempt_at=now()-interval '1 minute' where invoice_id=pg_temp.sid(31);
set local role service_role;
select set_config('test.retry_final',public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(31),'before_due','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)::text,true);
select pg_temp.check_statement((current_setting('test.retry_final')::jsonb->>'hasPayload')::boolean,'retry carries frozen payload evidence');
select pg_temp.check_statement(public.prepare_payment_reminder_delivery((current_setting('test.retry_final')::jsonb->>'deliveryId')::uuid,(current_setting('test.retry_final')::jsonb->>'leaseToken')::uuid,'{"from":"Changed sender","subject":"Changed","html":"Changed"}'::jsonb)->'payload'->>'html'='Synthetic frozen body','retry does not replace frozen payload');
select pg_temp.check_statement(not public.finish_payment_reminder_delivery((current_setting('test.retry_claim')::jsonb->>'deliveryId')::uuid,(current_setting('test.retry_claim')::jsonb->>'leaseToken')::uuid,'stale-provider-result'),'stale completion fenced after lease change');
select public.finish_payment_reminder_delivery((current_setting('test.retry_final')::jsonb->>'deliveryId')::uuid,(current_setting('test.retry_final')::jsonb->>'leaseToken')::uuid,null,'Synthetic ambiguous response');
reset role;
update public.payment_reminder_deliveries set next_attempt_at=now()-interval '1 minute' where invoice_id=pg_temp.sid(31);
set local role service_role;
select pg_temp.check_statement(not (public.claim_payment_reminder_delivery(pg_temp.sid(10),pg_temp.sid(31),'before_due','synthetic'||chr(64)||'example.invalid','en',(now() at time zone 'Asia/Bangkok')::date)->>'claimed')::boolean,'three attempts is a hard limit');
reset role;
update public.payment_reminder_deliveries set status='retry',first_attempt_at=now()-interval '24 hours',next_attempt_at=now()-interval '1 minute',lease_until=null where invoice_id=pg_temp.sid(32);
set local role service_role;
select public.payment_reminder_candidates(pg_temp.sid(10));
select pg_temp.check_statement((select status='failed' from public.payment_reminder_deliveries where invoice_id=pg_temp.sid(32)),'expired provider window becomes reconciliation-only');
select pg_temp.check_statement(public.set_public_reminder_preference(pg_temp.sid(10),pg_temp.sid(20),'pause'),'service verified capability can pause');
select pg_temp.check_statement(jsonb_array_length(public.payment_reminder_candidates(pg_temp.sid(10)))=0,'public pause suppresses outstanding catch-up');
select pg_temp.check_statement(public.set_public_reminder_preference(pg_temp.sid(10),pg_temp.sid(20),'opt_out'),'service verified capability can opt out');
select pg_temp.check_statement(jsonb_array_length(public.payment_reminder_candidates(pg_temp.sid(10)))=0,'public opt-out suppresses catch-up');
select pg_temp.check_statement(not public.set_public_reminder_preference(pg_temp.sid(10),pg_temp.sid(21),'resume'),'capability tenant target must match client');
select pg_temp.check_statement(public.set_public_reminder_preference(pg_temp.sid(10),pg_temp.sid(20),'resume'),'service verified capability can resume');
select pg_temp.check_statement(jsonb_array_length(public.payment_reminder_candidates(pg_temp.sid(10)))=1,'resume restores only unsent latest stage');
set local role authenticated;
select pg_temp.check_statement(not has_function_privilege('authenticated','public.set_public_reminder_preference(uuid,uuid,text)','execute'),'public preference database bypass restricted to service');
select public.reconcile_payment_reminder_delivery(pg_temp.sid(10),(current_setting('test.retry_claim')::jsonb->>'deliveryId')::uuid,'sent','SYNTHETIC-PROVIDER-EVIDENCE');
select public.reconcile_payment_reminder_delivery(pg_temp.sid(10),(select id from public.payment_reminder_deliveries where invoice_id=pg_temp.sid(32)),'resolved','SYNTHETIC-PROVIDER-CLOSED');
select pg_temp.check_statement((select count(*)=2 from public.audit_log where org_id=pg_temp.sid(10) and action='payment_reminder_reconciled'),'reconciliation records both provider outcomes');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.sid(4),'role','authenticated','aal','aal2')::text,true);
select pg_temp.statement_reject($$select public.reconcile_payment_reminder_delivery(pg_temp.sid(10),gen_random_uuid(),'sent','SYNTHETIC-EVIDENCE')$$);
reset role;
rollback;
