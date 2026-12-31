-- #201 e-Tax by Email settings and delivery log. Synthetic fixtures only; everything rolls back.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.ex_id(n integer) returns uuid language sql immutable as $$
  select ('e2010000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.ex_as(n integer) returns void language sql as $$
  select set_config('request.jwt.claim.sub', pg_temp.ex_id(n)::text, true),
    set_config('request.jwt.claims', jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.ex_id(n))::text, true);
$$;
create function pg_temp.ex_queue(inv integer, subject text, recipient text default 'buyer@buyer.example.test') returns jsonb language sql as $$
  select public.queue_etax_email_delivery(pg_temp.ex_id(10), pg_temp.ex_id(inv), 'INV',
    (select number from public.invoices where id = pg_temp.ex_id(inv)), null, subject, recipient,
    'synthetic.pdf', repeat('a', 64), 1024);
$$;

insert into auth.users(id) values (pg_temp.ex_id(1)), (pg_temp.ex_id(2)), (pg_temp.ex_id(3)), (pg_temp.ex_id(4));
insert into public.organizations(id, name, slug) values
  (pg_temp.ex_id(10), 'Synthetic e-Tax seller', 'synthetic-etax-201'),
  (pg_temp.ex_id(11), 'Synthetic other seller', 'synthetic-etax-other-201');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.ex_id(10), pg_temp.ex_id(1), 'owner'), (pg_temp.ex_id(10), pg_temp.ex_id(2), 'accountant'),
  (pg_temp.ex_id(10), pg_temp.ex_id(3), 'member'), (pg_temp.ex_id(11), pg_temp.ex_id(4), 'owner');
insert into public.clients(id, org_id, name, billing_address) values (pg_temp.ex_id(20), pg_temp.ex_id(10), 'Synthetic buyer', 'Synthetic buyer address');
insert into public.invoices(id, org_id, client_id, number, prices_include_vat) values
  (pg_temp.ex_id(30), pg_temp.ex_id(10), pg_temp.ex_id(20), 'DRAFT-ETAX-1', true),
  (pg_temp.ex_id(31), pg_temp.ex_id(10), pg_temp.ex_id(20), 'DRAFT-ETAX-2', true),
  (pg_temp.ex_id(32), pg_temp.ex_id(10), pg_temp.ex_id(20), 'DRAFT-ETAX-3', true);

select pg_temp.ex_as(1);
set local role authenticated;
select public.update_tax_business_profile(pg_temp.ex_id(10), 'Synthetic seller', 'Synthetic head office', '1111111111119', true, 700, true, 'Head office');
select public.save_org_branch(pg_temp.ex_id(10), '00000', 'Head office', null, null, true);
reset role;
insert into public.invoice_items(org_id, invoice_id, description, unit_price_satang, tax_rate_bps)
  select pg_temp.ex_id(10), pg_temp.ex_id(n), 'Synthetic priced line', 10700, 700 from unnest(array[30, 31, 32]) n;
set local role authenticated;
select public.issue_tax_invoice(pg_temp.ex_id(10), pg_temp.ex_id(n), (select version from public.invoices where id = pg_temp.ex_id(n)), gen_random_uuid(), 'TX', '00000')
  from unnest(array[30, 32]) n;
reset role;
select set_config('etax.subject30', format('[%s%s][INV][%s]', to_char(s.issue_date, 'DDMM'), extract(year from s.issue_date)::integer + 543, s.number), true),
  set_config('etax.subject32', format('[%s%s][INV][%s]', to_char(t.issue_date, 'DDMM'), extract(year from t.issue_date)::integer + 543, t.number), true)
from (select (snapshot #>> '{document,issueDate}')::date as issue_date, snapshot #>> '{document,number}' as number from public.invoice_snapshots where invoice_id = pg_temp.ex_id(30)) s,
  (select (snapshot #>> '{document,issueDate}')::date as issue_date, snapshot #>> '{document,number}' as number from public.invoice_snapshots where invoice_id = pg_temp.ex_id(32)) t;
select is((select snapshot #>> '{taxInvoice,docType}' from public.invoice_snapshots where invoice_id = pg_temp.ex_id(30)), 'TX', 'fixture issues a full tax invoice');
select matches(current_setting('etax.subject30'), '^\[[0-9]{8}\]\[INV\]\[TX-[^\[\]\s]+\]$', 'fixture subject has the scheme format with a Buddhist-era date');

-- Tables are read-only to members; every write goes through a checked command.
select ok(has_table_privilege('authenticated', 'public.etax_email_deliveries', 'SELECT'), 'finance readers can select the delivery log');
select ok(not has_table_privilege('authenticated', format('public.%I', t), p), format('authenticated has no direct %s on %s', p, t))
  from unnest(array['etax_email_settings', 'etax_email_deliveries']) t cross join unnest(array['INSERT', 'UPDATE', 'DELETE']) p;
select ok(not has_table_privilege('anon', format('public.%I', t), 'SELECT'), format('anonymous callers cannot read %s', t))
  from unnest(array['etax_email_settings', 'etax_email_deliveries']) t;
select ok(not has_function_privilege('anon', f, 'EXECUTE') and not has_function_privilege('service_role', f, 'EXECUTE') and has_function_privilege('authenticated', f, 'EXECUTE'), f || ' is a member command only')
  from unnest(array['public.save_etax_email_settings(uuid,boolean,text,text,text,bigint,boolean)',
    'public.queue_etax_email_delivery(uuid,uuid,text,text,text,text,text,text,text,integer)',
    'public.finish_etax_email_delivery(uuid,uuid,boolean,text,text)']) f;

-- Settings: owners and admins only, and enabling requires the scheme's eligibility.
select pg_temp.ex_as(2);
set local role authenticated;
select throws_ok($$select public.save_etax_email_settings(pg_temp.ex_id(10), false, null, null, null, null, false)$$, '42501', null, 'an accountant cannot change e-Tax by Email settings');
select pg_temp.ex_as(1);
select throws_like($$select public.save_etax_email_settings(pg_temp.ex_id(10), true, 'billing@seller.example.test', null, null, 1200000000, false)$$, '%approval is required%', 'enabling needs Revenue Department approval');
select throws_like($$select public.save_etax_email_settings(pg_temp.ex_id(10), true, 'billing@seller.example.test', null, null, 3000000001, true)$$, '%30 million baht%', 'revenue above 30 million baht is not eligible');
select throws_like($$select public.save_etax_email_settings(pg_temp.ex_id(10), true, 'billing@seller.example.test', null, null, null, true)$$, '%30 million baht%', 'revenue must be declared');
select throws_like($$select public.save_etax_email_settings(pg_temp.ex_id(10), true, null, null, null, 1200000000, true)$$, '%sender mailbox%', 'enabling needs a sender mailbox');
select throws_like($$select public.save_etax_email_settings(pg_temp.ex_id(10), true, 'csemail@etax.teda.th', null, null, 1200000000, true)$$, '%must differ%', 'sender cannot be the archive copy');
select throws_ok($$select public.save_etax_email_settings(pg_temp.ex_id(10), false, 'Buyer <x@y.test>', null, null, null, false)$$, '23514', null, 'a display name or list is not a stored mailbox');
select lives_ok($$select public.save_etax_email_settings(pg_temp.ex_id(10), true, ' Billing@Seller.Example.test ', 'Synthetic Seller', null, 3000000000, true)$$, 'owner enables at exactly the revenue cap');
select is((select array[sender_email, archive_email] from public.etax_email_settings where org_id = pg_temp.ex_id(10)),
  array['billing@seller.example.test', 'csemail@etax.teda.th'], 'sender is normalized and the archive copy defaults to the scheme mailbox');
select pg_temp.ex_as(2);
select is((select count(*)::integer from public.etax_email_settings), 1, 'accountants read their workspace settings');
select pg_temp.ex_as(3);
select is((select count(*)::integer from public.etax_email_settings), 0, 'members cannot read e-Tax settings');
select pg_temp.ex_as(4);
select is((select count(*)::integer from public.etax_email_settings), 0, 'another workspace cannot read the settings');
select throws_ok($$select public.save_etax_email_settings(pg_temp.ex_id(10), false, null, null, null, null, false)$$, '42501', null, 'another workspace cannot change the settings');

-- Queueing rechecks role, the issued document and the exact subject.
select pg_temp.ex_as(3);
select throws_ok($$select pg_temp.ex_queue(30, current_setting('etax.subject30'))$$, '42501', null, 'members cannot send');
select pg_temp.ex_as(2);
select throws_like($$select pg_temp.ex_queue(30, '[01012569][INV][WRONG]')$$, '%subject does not match%', 'a subject that does not match the issued invoice is refused');
select throws_like($$select pg_temp.ex_queue(30, replace(current_setting('etax.subject30'), '][', '] ['))$$, '%subject does not match%', 'spaces between brackets are refused');
select throws_like($$select pg_temp.ex_queue(31, '[01012569][INV][DRAFT-ETAX-2]')$$, '%Only issued%', 'drafts cannot be sent');
select throws_like($$select pg_temp.ex_queue(30, current_setting('etax.subject30'), 'csemail@etax.teda.th')$$, '%must differ%', 'the buyer cannot be the archive copy');
select throws_like($$select pg_temp.ex_queue(30, current_setting('etax.subject30'), 'a@buyer.example.test,b@buyer.example.test')$$, '%exactly one buyer%', 'only one buyer mailbox is accepted');
select throws_ok($$select public.queue_etax_email_delivery(pg_temp.ex_id(10), pg_temp.ex_id(30), 'INV', (select number from public.invoices where id = pg_temp.ex_id(30)), null,
  current_setting('etax.subject30'), 'buyer@buyer.example.test', 'synthetic.pdf', repeat('a', 64), 3000001)$$, '23514', null, 'attachments above 3 MB are refused');
select lives_ok($$select pg_temp.ex_queue(30, current_setting('etax.subject30'), ' Buyer@Buyer.Example.test ')$$, 'accountant queues the first attempt');
select is((select array[status, attempt::text, recipient_email, archive_email, sender_email] from public.etax_email_deliveries where invoice_id = pg_temp.ex_id(30)),
  array['queued', '1', 'buyer@buyer.example.test', 'csemail@etax.teda.th', 'billing@seller.example.test'], 'the attempt records To, CC and sender from the settings');
select throws_like($$select pg_temp.ex_queue(30, current_setting('etax.subject30'))$$, '%already in progress%', 'one send runs at a time');

-- Only the sender records the result, once.
select pg_temp.ex_as(1);
select is(public.finish_etax_email_delivery(pg_temp.ex_id(10), (select id from public.etax_email_deliveries where invoice_id = pg_temp.ex_id(30) and attempt = 1), true, 'mock-1', null), false, 'another member cannot record the result');
select pg_temp.ex_as(2);
select is(public.finish_etax_email_delivery(pg_temp.ex_id(10), (select id from public.etax_email_deliveries where invoice_id = pg_temp.ex_id(30) and attempt = 1), false, null, E'451 4.3.0 Mock temporary failure\r\nsecond line'), true, 'the sender records a failure');
select is((select array[status, error_summary] from public.etax_email_deliveries where invoice_id = pg_temp.ex_id(30) and attempt = 1),
  array['failed', '451 4.3.0 Mock temporary failure second line'], 'the failure keeps a one-line error summary');
select is(public.finish_etax_email_delivery(pg_temp.ex_id(10), (select id from public.etax_email_deliveries where invoice_id = pg_temp.ex_id(30) and attempt = 1), true, 'mock-1', null), false, 'a finished attempt cannot be rewritten');

-- Retry is a new attempt; after one is sent the invoice cannot be sent again.
select lives_ok($$select pg_temp.ex_queue(30, current_setting('etax.subject30'))$$, 'retry after a failure');
select is(public.finish_etax_email_delivery(pg_temp.ex_id(10), (select id from public.etax_email_deliveries where invoice_id = pg_temp.ex_id(30) and attempt = 2), true, '<mock-2@mock.smtp.test>', null), true, 'the retry is recorded as sent');
select is((select array_agg(status order by attempt) from public.etax_email_deliveries where invoice_id = pg_temp.ex_id(30)), array['failed', 'sent'], 'the log keeps both attempts');
select is((select message_id from public.etax_email_deliveries where invoice_id = pg_temp.ex_id(30) and status = 'sent'), '<mock-2@mock.smtp.test>', 'the sent attempt keeps the SMTP message id');
select throws_like($$select pg_temp.ex_queue(30, current_setting('etax.subject30'))$$, '%already sent%', 'a sent tax invoice is not sent twice');

-- A send whose result never came back becomes a failed attempt after 15 minutes.
select lives_ok($$select pg_temp.ex_queue(32, current_setting('etax.subject32'))$$, 'second invoice queued');
reset role;
update public.etax_email_deliveries set created_at = now() - interval '20 minutes' where invoice_id = pg_temp.ex_id(32);
set local role authenticated;
select lives_ok($$select pg_temp.ex_queue(32, current_setting('etax.subject32'))$$, 'a stale send does not block a retry');
select is((select array_agg(status || ':' || coalesce(error_summary, '') order by attempt) from public.etax_email_deliveries where invoice_id = pg_temp.ex_id(32)),
  array['failed:ไม่ได้รับผลการส่ง / The send was interrupted before its result was recorded', 'queued:'], 'the stale attempt is recorded as interrupted');

-- Visibility and audit.
select is((select count(*)::integer from public.etax_email_deliveries), 4, 'accountants read the delivery log');
select pg_temp.ex_as(3);
select is((select count(*)::integer from public.etax_email_deliveries), 0, 'members cannot read the delivery log');
select pg_temp.ex_as(4);
select is((select count(*)::integer from public.etax_email_deliveries), 0, 'another workspace cannot read the delivery log');
select throws_ok($$select pg_temp.ex_queue(30, current_setting('etax.subject30'))$$, '42501', null, 'another workspace cannot send');

select pg_temp.ex_as(1);
select lives_ok($$select public.save_etax_email_settings(pg_temp.ex_id(10), false, 'billing@seller.example.test', null, null, 1200000000, true)$$, 'owner disables e-Tax by Email');
select pg_temp.ex_as(2);
select throws_like($$select pg_temp.ex_queue(31, '[01012569][INV][DRAFT-ETAX-2]')$$, '%not enabled%', 'sending stops while disabled');
reset role;
select is((select array_agg(action order by created_at, action) from public.audit_log where entity = 'invoice' and entity_id = pg_temp.ex_id(30) and action like 'etax_email_%'),
  array['etax_email_failed', 'etax_email_queued', 'etax_email_queued', 'etax_email_sent'], 'every queue and result is audited');
select ok(exists(select 1 from public.audit_log where entity = 'etax_email_settings' and entity_id = pg_temp.ex_id(10) and actor_id = pg_temp.ex_id(1)), 'settings changes are audited');

-- Registry coverage for the new tables.
select is((select count(*)::integer from private.guardrail_table_rules where table_name in ('etax_email_settings', 'etax_email_deliveries') and access_kind = 'module' and read_modules = '{finance}' and write_modules = '{finance}'), 2, 'both tables are finance module tables');
select is(private.module_for_table('etax_email_deliveries'), 'finance', 'delivery writes are guarded as finance actions');
select ok(exists(select 1 from pg_trigger where tgrelid = format('public.%I', t)::regclass and tgname = 'guard_module_action'), t || ' has the module action guard')
  from unnest(array['etax_email_settings', 'etax_email_deliveries']) t;
select is((select count(*)::integer from information_schema.columns c where c.table_schema = 'public' and c.table_name in ('etax_email_settings', 'etax_email_deliveries')
  and not exists(select 1 from public.privacy_classification p where p.table_name = c.table_name and p.column_name = c.column_name)), 0, 'every column is classified');

select * from finish();
rollback;
