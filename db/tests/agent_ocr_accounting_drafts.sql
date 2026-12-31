-- Isolated pgTAP suite for AI Agent OCR draft bills and journals with confirmation (#336).
-- Uses synthetic accounts and fake workspace data only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.ocr_draft_id(n integer) returns uuid language sql immutable as $$
  select ('f3360000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
grant execute on function pg_temp.ocr_draft_id(integer) to authenticated;

insert into auth.users(id) values
  (pg_temp.ocr_draft_id(1)),
  (pg_temp.ocr_draft_id(2)),
  (pg_temp.ocr_draft_id(3));

insert into public.organizations(id, name, slug) values
  (pg_temp.ocr_draft_id(10), 'Synthetic OCR Accounting Co., Ltd.', 'synthetic-ocr-accounting');

insert into public.memberships(org_id, user_id, role) values
  (pg_temp.ocr_draft_id(10), pg_temp.ocr_draft_id(1), 'owner'),
  (pg_temp.ocr_draft_id(10), pg_temp.ocr_draft_id(2), 'accountant'),
  (pg_temp.ocr_draft_id(10), pg_temp.ocr_draft_id(3), 'member');

-- Owner installs reference chart and assigns sales-only role to member 3
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'sub', pg_temp.ocr_draft_id(1), 'aal', 'aal1')::text, true);
select set_config('request.jwt.claim.sub', pg_temp.ocr_draft_id(1)::text, true);
set local role authenticated;

select lives_ok($$select public.install_thai_sme_chart(pg_temp.ocr_draft_id(10))$$, 'owner installs Thai SME chart');
select lives_ok($$select public.set_member_roles(pg_temp.ocr_draft_id(10), pg_temp.ocr_draft_id(3), array['sales'])$$, 'owner sets member 3 to sales role');

-- Sales member is blocked server-side from proposing an OCR accounting draft
reset role;
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'sub', pg_temp.ocr_draft_id(3), 'aal', 'aal1')::text, true);
select set_config('request.jwt.claim.sub', pg_temp.ocr_draft_id(3)::text, true);
set local role authenticated;

select throws_ok(
  $$select public.propose_agent_approval(
    pg_temp.ocr_draft_id(10),
    'draft',
    'propose_ocr_draft',
    'OCR Draft Bill: Synthetic Stationery (฿1,070.00)',
    '{"version":1,"draftKind":"bill","fields":{"vendor":"Synthetic Stationery","issueDate":"2025-03-10","currency":"THB","subtotalSatang":100000,"vatSatang":7000,"totalSatang":107000},"bill":{"category":"other","notes":"Doc: SYN-001"},"journal":{"memo":"Synthetic Stationery","lines":[]}}'::jsonb,
    0
  )$$,
  '42501',
  null,
  'sales member without finance write role cannot create OCR accounting draft'
);

-- Accountant creates a draft bill with mismatched totals: draft queues as pending and NEVER auto-posts
reset role;
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'sub', pg_temp.ocr_draft_id(2), 'aal', 'aal1')::text, true);
select set_config('request.jwt.claim.sub', pg_temp.ocr_draft_id(2)::text, true);
set local role authenticated;

select throws_ok(
  $$select public.propose_agent_approval(
    pg_temp.ocr_draft_id(10), 'draft', 'propose_ocr_draft', 'Forged synthetic confirmation',
    '{"version":1,"draftKind":"bill","confirmedRecord":{}}'::jsonb, 0
  )$$,
  '22023',
  'OCR drafts cannot include a confirmation record',
  'caller cannot forge a confirmation marker to bypass the confirmation RPC'
);
select is((select count(*)::int from public.agent_approvals where org_id = pg_temp.ocr_draft_id(10)), 0, 'forged draft is not saved');

select is(
  (select status from public.propose_agent_approval(
    pg_temp.ocr_draft_id(10),
    'draft',
    'propose_ocr_draft',
    'OCR Draft Bill: Synthetic Cloud Host (฿1,200.00)',
    '{"version":1,"draftKind":"bill","fields":{"vendor":"Synthetic Cloud Host","issueDate":"2025-03-15","currency":"THB","subtotalSatang":100000,"vatSatang":7000,"totalSatang":120000},"bill":{"category":"infra","notes":"Doc: SYN-INV-100"},"journal":{"memo":"Synthetic Cloud Host","lines":[]}}'::jsonb,
    0
  )),
  'pending',
  'OCR draft starts as pending'
);

select is((select count(*)::int from public.costs where org_id = pg_temp.ocr_draft_id(10)), 0, 'draft creation never auto-posts to costs');
select is((select count(*)::int from public.journal_entries where org_id = pg_temp.ocr_draft_id(10)), 0, 'draft creation never auto-posts to journal_entries');

-- Generic decide_agent_approval cannot bypass confirm_agent_ocr_draft
select throws_ok(
  $$select public.decide_agent_approval(
    pg_temp.ocr_draft_id(10),
    (select id from public.agent_approvals where org_id = pg_temp.ocr_draft_id(10) limit 1),
    'approved',
    'Bypass attempt'
  )$$,
  '22023',
  'Confirm OCR accounting drafts with confirm_agent_ocr_draft',
  'generic approval RPC cannot bypass OCR draft confirmation'
);

-- Wrong total (subtotal + VAT != total) is rejected at confirmation
select throws_ok(
  $$select public.confirm_agent_ocr_draft(
    pg_temp.ocr_draft_id(10),
    (select id from public.agent_approvals where org_id = pg_temp.ocr_draft_id(10) limit 1),
    null,
    'Attempt confirm with wrong OCR total'
  )$$,
  '22023',
  'Subtotal plus VAT does not equal total in satang',
  'mismatched OCR total cannot be confirmed'
);

select set_config('test.ocr_approval_id', (select id::text from public.agent_approvals where org_id = pg_temp.ocr_draft_id(10) and status = 'pending' limit 1), true);

-- Non-finance sales member cannot confirm even with corrected payload
reset role;
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'sub', pg_temp.ocr_draft_id(3), 'aal', 'aal1')::text, true);
select set_config('request.jwt.claim.sub', pg_temp.ocr_draft_id(3)::text, true);
set local role authenticated;

select throws_ok(
  $$select public.confirm_agent_ocr_draft(
    pg_temp.ocr_draft_id(10),
    current_setting('test.ocr_approval_id')::uuid,
    '{"version":1,"draftKind":"bill","fields":{"vendor":"Synthetic Cloud Host","issueDate":"2025-03-15","currency":"THB","subtotalSatang":100000,"vatSatang":7000,"totalSatang":107000},"bill":{"category":"infra","notes":"Doc: SYN-INV-100"},"journal":{"memo":"Synthetic Cloud Host","lines":[]}}'::jsonb,
    'Sales attempt'
  )$$,
  '42501',
  null,
  'sales member is denied server-side when confirming OCR draft'
);

-- Accountant confirms corrected bill payload -> posts exactly once into public.costs
reset role;
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'sub', pg_temp.ocr_draft_id(2), 'aal', 'aal1')::text, true);
select set_config('request.jwt.claim.sub', pg_temp.ocr_draft_id(2)::text, true);
set local role authenticated;

reset role;
create function pg_temp.reject_ocr_guardrail_event() returns trigger language plpgsql as $$
begin
  if new.source = 'guardrail' and new.event = 'tool_confirmed' then
    raise exception 'Synthetic OCR audit outage';
  end if;
  return new;
end;
$$;
create trigger synthetic_ocr_audit_outage before insert on public.security_events
  for each row execute function pg_temp.reject_ocr_guardrail_event();
set local role authenticated;
select throws_ok(
  $$select public.confirm_agent_ocr_draft(
    pg_temp.ocr_draft_id(10),
    (select id from public.agent_approvals where org_id = pg_temp.ocr_draft_id(10) limit 1),
    '{"version":1,"draftKind":"bill","fields":{"vendor":"Synthetic Cloud Host","issueDate":"2025-03-15","currency":"THB","subtotalSatang":100000,"vatSatang":7000,"totalSatang":107000},"bill":{"category":"infra","notes":"Doc: SYN-INV-100"},"journal":{"memo":"Synthetic Cloud Host","lines":[]}}'::jsonb,
    'Verified against original synthetic receipt'
  )$$,
  'P0001', 'Synthetic OCR audit outage',
  'security audit failure aborts OCR posting'
);
select is((select count(*)::int from public.costs where org_id = pg_temp.ocr_draft_id(10)), 0, 'failed confirmation leaves no cost');
select is((select status from public.agent_approvals where id = current_setting('test.ocr_approval_id')::uuid), 'pending', 'failed confirmation leaves draft pending');
reset role;
select is((select count(*)::int from public.audit_log where entity = 'guardrail' and entity_id = current_setting('test.ocr_approval_id')::uuid), 0, 'failed confirmation leaves no guardrail audit');
drop trigger synthetic_ocr_audit_outage on public.security_events;
set local role authenticated;

select lives_ok(
  $$select public.confirm_agent_ocr_draft(
    pg_temp.ocr_draft_id(10),
    (select id from public.agent_approvals where org_id = pg_temp.ocr_draft_id(10) limit 1),
    '{"version":1,"draftKind":"bill","fields":{"vendor":"Synthetic Cloud Host","issueDate":"2025-03-15","currency":"THB","subtotalSatang":100000,"vatSatang":7000,"totalSatang":107000},"bill":{"category":"infra","notes":"Doc: SYN-INV-100"},"journal":{"memo":"Synthetic Cloud Host","lines":[]}}'::jsonb,
    'Verified against original synthetic receipt'
  )$$,
  'accountant confirms corrected OCR draft bill'
);

select is((select count(*)::int from public.costs where org_id = pg_temp.ocr_draft_id(10)), 1, 'confirmed bill creates one cost row');
select is((select amount_satang from public.costs where org_id = pg_temp.ocr_draft_id(10)), 107000::bigint, 'confirmed bill stores exact satang');

-- Re-confirming the same draft is blocked
select throws_ok(
  $$select public.confirm_agent_ocr_draft(
    pg_temp.ocr_draft_id(10),
    (select id from public.agent_approvals where org_id = pg_temp.ocr_draft_id(10) limit 1),
    null,
    'Duplicate confirm'
  )$$,
  '22023',
  'OCR draft has already been decided',
  'cannot confirm an already confirmed OCR draft'
);

reset role;
select is((select count(*)::int from public.audit_log where entity = 'guardrail' and entity_id = current_setting('test.ocr_approval_id')::uuid and action = 'tool_confirmed'), 1, 'confirmation and refused replay write exactly one guardrail audit');
select is((select actor_id from public.audit_log where entity = 'guardrail' and entity_id = current_setting('test.ocr_approval_id')::uuid), pg_temp.ocr_draft_id(2), 'confirmation audit binds the actual finance actor');
select is((select count(*)::int from public.security_events where org_id = pg_temp.ocr_draft_id(10) and source = 'guardrail' and event = 'tool_confirmed'), 1, 'OCR confirmation reaches the security trail atomically');

-- Owner locks January 2025 and confirms a balanced OCR draft journal
reset role;
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'sub', pg_temp.ocr_draft_id(1), 'aal', 'aal1')::text, true);
select set_config('request.jwt.claim.sub', pg_temp.ocr_draft_id(1)::text, true);
set local role authenticated;

select lives_ok($$select public.update_finance_lock_date(pg_temp.ocr_draft_id(10), '2025-01-31')$$, 'owner locks January 2025');

select is(
  (select status from public.propose_agent_approval(
    pg_temp.ocr_draft_id(10),
    'draft',
    'propose_ocr_draft',
    'OCR Draft Journal: Synthetic Office Supply (฿535.00)',
    '{"version":1,"draftKind":"journal","fields":{"vendor":"Synthetic Office Supply","issueDate":"2025-01-20","currency":"THB","subtotalSatang":50000,"vatSatang":3500,"totalSatang":53500},"bill":{"category":"other","notes":""},"journal":{"memo":"Synthetic Office Supply #SYN-020","lines":[{"accountCode":"6100","debitSatang":50000,"creditSatang":0},{"accountCode":"1140","debitSatang":3500,"creditSatang":0},{"accountCode":"1120","debitSatang":0,"creditSatang":53500}]}}'::jsonb,
    0
  )),
  'pending',
  'OCR journal draft starts as pending'
);

select is((select count(*)::int from public.journal_entries where org_id = pg_temp.ocr_draft_id(10)), 0, 'journal draft does not post before confirmation');

select lives_ok(
  $$select public.confirm_agent_ocr_draft(
    pg_temp.ocr_draft_id(10),
    (select id from public.agent_approvals where org_id = pg_temp.ocr_draft_id(10) and status = 'pending' limit 1),
    null,
    'Confirmed balanced journal lines'
  )$$,
  'owner confirms balanced OCR draft journal'
);

select is((select count(*)::int from public.journal_entries where org_id = pg_temp.ocr_draft_id(10)), 1, 'confirmed journal draft creates one journal entry');
select is((select sum(debit_satang) from public.journal_lines where org_id = pg_temp.ocr_draft_id(10)), 53500::numeric, 'confirmed journal debits equal 53,500 satang');
select is((select sum(credit_satang) from public.journal_lines where org_id = pg_temp.ocr_draft_id(10)), 53500::numeric, 'confirmed journal credits equal 53,500 satang');
select is((public.verify_close_activity_chain(pg_temp.ocr_draft_id(10))->>'ok')::boolean, true, 'close activity hash chain stays valid');

reset role;
select is((select count(*)::int from public.security_events where org_id = pg_temp.ocr_draft_id(10) and source = 'guardrail' and event = 'tool_confirmed'), 2, 'bill and journal confirmations each record one security decision');

select * from finish();
rollback;
