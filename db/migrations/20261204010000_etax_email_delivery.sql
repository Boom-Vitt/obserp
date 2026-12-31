-- #201 e-Tax Invoice by Email (Revenue Department scheme for VAT-registered sellers with annual
-- revenue up to 30 million baht). The seller emails one tax invoice file per message from the
-- mailbox it registered with the Revenue Department: To exactly one buyer address, CC the scheme's
-- timestamping/archive mailbox (csemail@etax.teda.th by default). Subject format, per the
-- Revenue Department manual (11 Jan 2561): [ddmmyyyy (Buddhist year)][INV|DBN][number][reference].
--
-- Settings and the per-document delivery log are read-only tables; every write goes through the
-- commands below, which recheck finance role, finance edit permission, scheme eligibility and the
-- issued document before a row changes. The SMTP send itself runs in the application between
-- queue_etax_email_delivery and finish_etax_email_delivery.

create table public.etax_email_settings (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  enabled boolean not null default false,
  sender_email text check (sender_email is null or (length(sender_email) between 6 and 254
    and sender_email ~ '^[a-z0-9._%+-]+@[a-z0-9-]+(\.[a-z0-9-]+)+$')),
  sender_name text check (sender_name is null or (length(btrim(sender_name)) between 1 and 120 and sender_name !~ '[[:cntrl:]<>"]')),
  archive_email text not null default 'csemail@etax.teda.th' check (length(archive_email) between 6 and 254
    and archive_email ~ '^[a-z0-9._%+-]+@[a-z0-9-]+(\.[a-z0-9-]+)+$'),
  -- Declared revenue for the current tax year or accounting period, in satang.
  annual_revenue_satang bigint check (annual_revenue_satang is null or annual_revenue_satang between 0 and 9007199254740991),
  -- The owner confirms the Revenue Department approved the workspace (ก.อ.01) and registered the sender mailbox.
  rd_registered boolean not null default false,
  updated_by_id uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  check (sender_email is distinct from archive_email),
  -- Scheme eligibility holds whenever sending is enabled.
  check (not enabled or (sender_email is not null and rd_registered
    and annual_revenue_satang is not null and annual_revenue_satang <= 3000000000))
);
create index etax_email_settings_updated_by_id_fk_idx on public.etax_email_settings(updated_by_id);

create table public.etax_email_deliveries (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  invoice_id uuid not null,
  attempt integer not null check (attempt between 1 and 1000),
  status text not null default 'queued' check (status in ('queued','sent','failed')),
  document_kind text not null check (document_kind in ('INV','DBN')),
  document_number text not null check (length(document_number) between 1 and 64 and document_number ~ '^[^\[\]\s]+$' and document_number !~ '[[:cntrl:]]'),
  reference_number text check (reference_number is null or (length(reference_number) between 1 and 64
    and reference_number ~ '^[^\[\]\s]+$' and reference_number !~ '[[:cntrl:]]')),
  subject text not null check (length(subject) <= 200 and subject ~ '^\[[0-9]{8}\]\[(INV|DBN)\]\[[^\[\]\s]+\](\[[^\[\]\s]+\])?$'),
  recipient_email text not null check (length(recipient_email) between 6 and 254 and recipient_email ~ '^[a-z0-9._%+-]+@[a-z0-9-]+(\.[a-z0-9-]+)+$'),
  sender_email text not null check (length(sender_email) between 6 and 254 and sender_email ~ '^[a-z0-9._%+-]+@[a-z0-9-]+(\.[a-z0-9-]+)+$'),
  archive_email text not null check (length(archive_email) between 6 and 254 and archive_email ~ '^[a-z0-9._%+-]+@[a-z0-9-]+(\.[a-z0-9-]+)+$'),
  attachment_name text not null check (length(attachment_name) between 5 and 120 and attachment_name ~ '^[A-Za-z0-9._-]+\.pdf$'),
  attachment_sha256 text not null check (attachment_sha256 ~ '^[0-9a-f]{64}$'),
  -- One file per email, at most 3 MB.
  attachment_bytes integer not null check (attachment_bytes between 1 and 3000000),
  message_id text check (message_id is null or (length(message_id) between 1 and 300 and message_id !~ '[[:cntrl:]]')),
  error_summary text check (error_summary is null or (length(error_summary) between 1 and 500 and error_summary !~ '[[:cntrl:]]')),
  created_by_id uuid not null references auth.users(id),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  finished_at timestamptz,
  unique (org_id, invoice_id, attempt),
  foreign key (org_id, invoice_id) references public.invoices(org_id, id) on delete cascade,
  check ((status = 'queued') = (finished_at is null)),
  check ((status = 'failed') = (error_summary is not null)),
  check (status = 'sent' or message_id is null),
  check ((document_kind = 'DBN') = (reference_number is not null)),
  check (recipient_email <> archive_email and recipient_email <> sender_email)
);
-- A tax invoice reaches the archive mailbox once; one send runs at a time.
create unique index etax_email_deliveries_one_sent on public.etax_email_deliveries(org_id, invoice_id) where status = 'sent';
create unique index etax_email_deliveries_one_queued on public.etax_email_deliveries(org_id, invoice_id) where status = 'queued';
create index etax_email_deliveries_created_by_id_fk_idx on public.etax_email_deliveries(created_by_id);
create index etax_email_deliveries_recent on public.etax_email_deliveries(org_id, created_at desc);

alter table public.etax_email_settings enable row level security;
alter table public.etax_email_settings force row level security;
alter table public.etax_email_deliveries enable row level security;
alter table public.etax_email_deliveries force row level security;
revoke all on public.etax_email_settings, public.etax_email_deliveries from public, anon, authenticated, service_role;
grant select on public.etax_email_settings, public.etax_email_deliveries to authenticated;
create policy finance_read on public.etax_email_settings for select to authenticated using (private.is_org_finance(org_id));
create policy finance_read on public.etax_email_deliveries for select to authenticated using (private.is_org_finance(org_id));

insert into private.guardrail_table_rules(schema_name,table_name,access_kind,read_modules,write_modules,reason) values
 ('public','etax_email_settings','module',array['finance'],array['finance'],'e-Tax by Email sender mailbox, archive copy recipient and scheme eligibility; writes through save_etax_email_settings'),
 ('public','etax_email_deliveries','module',array['finance'],array['finance'],'Per-document e-Tax by Email delivery log; writes through queue/finish commands');
do $$
declare t text;
begin
  foreach t in array array['etax_email_settings','etax_email_deliveries'] loop
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))', t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using (private.workspace_sso_allowed(org_id)) with check (private.workspace_sso_allowed(org_id))', t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using (private.has_any_module(org_id,''{finance}''::text[]))', t);
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check (private.has_any_module(org_id,''{finance}''::text[]))', t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using (private.has_any_module(org_id,''{finance}''::text[])) with check (private.has_any_module(org_id,''{finance}''::text[]))', t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using (private.has_any_module(org_id,''{finance}''::text[]))', t);
    execute format('create policy module_view on public.%I as restrictive for select to authenticated using (private.has_module_action(org_id,''finance'',''access''))', t);
    execute format('create trigger guard_module_action before insert or update or delete on public.%I for each row execute function private.guard_module_action()', t);
  end loop;
end;
$$;

-- Saving settings and sending a document are edits in the finance module, including the first row.
do $$
declare original text := pg_get_functiondef('private.guard_module_action()'::regprocedure); corrected text;
begin
  corrected := replace(original, E'''clinic_settings'',''clinic_fhir_links'') then action_key:=''edit'';',
    E'''clinic_settings'',''clinic_fhir_links'',''etax_email_settings'',''etax_email_deliveries'') then action_key:=''edit'';');
  if corrected = original then raise exception 'Expected the edit-only action mapping'; end if;
  execute corrected;
end;
$$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.table_name, c.column_name,
  case when c.column_name in ('recipient_email','sender_email','sender_name','created_by_id','updated_by_id','error_summary') then 'personal' else 'internal' end,
  case when c.column_name in ('recipient_email','sender_email','sender_name','created_by_id','updated_by_id','error_summary') then 'unverified' else 'metadata' end,
  true
from information_schema.columns c
where c.table_schema='public' and c.table_name in ('etax_email_settings','etax_email_deliveries')
on conflict (table_name,column_name) do nothing;

create function public.save_etax_email_settings(
  p_org_id uuid, p_enabled boolean, p_sender_email text, p_sender_name text,
  p_archive_email text, p_annual_revenue_satang bigint, p_rd_registered boolean)
returns public.etax_email_settings language plpgsql security definer set search_path = '' as $$
declare
  v_sender text := nullif(lower(btrim(coalesce(p_sender_email, ''))), '');
  v_name text := nullif(btrim(coalesce(p_sender_name, '')), '');
  v_archive text := coalesce(nullif(lower(btrim(coalesce(p_archive_email, ''))), ''), 'csemail@etax.teda.th');
  v_row public.etax_email_settings;
begin
  if p_org_id is null or not private.is_org_staff(p_org_id) then
    raise exception 'Only workspace owners and admins can change e-Tax by Email settings' using errcode = '42501';
  end if;
  perform private.require_module_action(p_org_id, 'finance', 'edit');
  if p_enabled is null or p_rd_registered is null then raise exception 'Invalid e-Tax by Email settings' using errcode = '22023'; end if;
  if p_annual_revenue_satang is not null and p_annual_revenue_satang < 0 then
    raise exception 'รายได้ต่อปีต้องไม่ติดลบ / Annual revenue cannot be negative';
  end if;
  if p_enabled and v_sender is null then
    raise exception 'ต้องระบุอีเมลผู้ส่งที่ลงทะเบียนกับกรมสรรพากร / A sender mailbox registered with the Revenue Department is required';
  end if;
  if p_enabled and not p_rd_registered then
    raise exception 'ต้องได้รับอนุมัติจากกรมสรรพากรก่อนเปิดใช้ / Revenue Department approval is required before enabling';
  end if;
  if p_enabled and (p_annual_revenue_satang is null or p_annual_revenue_satang > 3000000000) then
    raise exception 'e-Tax by Email ใช้ได้เฉพาะผู้มีรายได้ไม่เกิน 30 ล้านบาทต่อปี / e-Tax by Email is limited to sellers with annual revenue up to 30 million baht';
  end if;
  if v_sender = v_archive then
    raise exception 'อีเมลผู้ส่งต้องไม่ซ้ำกับอีเมลสำเนาของระบบ / The sender and archive copy addresses must differ';
  end if;

  insert into public.etax_email_settings(org_id, enabled, sender_email, sender_name, archive_email, annual_revenue_satang, rd_registered, updated_by_id, updated_at)
  values (p_org_id, p_enabled, v_sender, v_name, v_archive, p_annual_revenue_satang, p_rd_registered, auth.uid(), now())
  on conflict (org_id) do update set enabled = excluded.enabled, sender_email = excluded.sender_email, sender_name = excluded.sender_name,
    archive_email = excluded.archive_email, annual_revenue_satang = excluded.annual_revenue_satang,
    rd_registered = excluded.rd_registered, updated_by_id = excluded.updated_by_id, updated_at = now()
  returning * into v_row;

  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
  values (p_org_id, auth.uid(), 'etax_email_settings', p_org_id, 'updated', 'Updated e-Tax by Email settings',
    jsonb_build_object('enabled', v_row.enabled, 'archive_email', v_row.archive_email, 'rd_registered', v_row.rd_registered));
  return v_row;
end;
$$;
revoke all on function public.save_etax_email_settings(uuid,boolean,text,text,text,bigint,boolean) from public, anon, service_role;
grant execute on function public.save_etax_email_settings(uuid,boolean,text,text,text,bigint,boolean) to authenticated;

create function public.queue_etax_email_delivery(
  p_org_id uuid, p_invoice_id uuid, p_document_kind text, p_document_number text, p_reference_number text,
  p_subject text, p_recipient_email text, p_attachment_name text, p_attachment_sha256 text, p_attachment_bytes integer)
returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  v_settings public.etax_email_settings;
  v_invoice record;
  v_document jsonb;
  v_number text;
  v_reference text;
  v_kind text;
  v_issue date;
  v_expected text;
  v_recipient text := lower(btrim(coalesce(p_recipient_email, '')));
  v_attempt integer;
  v_id uuid;
begin
  if p_org_id is null or not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins and accountants can send e-Tax by Email' using errcode = '42501';
  end if;
  perform private.require_module_action(p_org_id, 'finance', 'edit');
  select * into v_settings from public.etax_email_settings where org_id = p_org_id;
  if not found or not v_settings.enabled then
    raise exception 'ยังไม่ได้เปิดใช้ e-Tax by Email / e-Tax by Email is not enabled for this workspace';
  end if;

  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended('etax_email:' || p_invoice_id::text, 201));
  select i.id, i.number, i.status, i.issued_snapshot_id, i.debit_note_of into v_invoice
    from public.invoices i where i.org_id = p_org_id and i.id = p_invoice_id;
  if not found then raise exception 'Invoice not found' using errcode = 'P0002'; end if;
  if v_invoice.issued_snapshot_id is null or v_invoice.status in ('draft', 'cancelled') then
    raise exception 'ส่งได้เฉพาะใบกำกับภาษีที่ออกแล้วและไม่ถูกยกเลิก / Only issued, uncancelled tax invoices can be sent';
  end if;
  select coalesce(r.snapshot, s.snapshot), coalesce(r.number, v_invoice.number) into v_document, v_number
    from public.invoice_snapshots s
    left join public.invoice_tax_replacements r on r.org_id = s.org_id and r.invoice_id = s.invoice_id
    where s.org_id = p_org_id and s.invoice_id = p_invoice_id and s.id = v_invoice.issued_snapshot_id;
  if v_document is null then raise exception 'Issued document unavailable' using errcode = 'P0002'; end if;
  if v_document #>> '{taxInvoice,docType}' is distinct from 'TX' then
    raise exception 'e-Tax by Email รับเฉพาะใบกำกับภาษีเต็มรูป / e-Tax by Email accepts full tax invoices only';
  end if;
  if coalesce(v_document #>> '{seller,vatRegistered}', 'false') <> 'true' then
    raise exception 'ผู้ขายในเอกสารนี้ไม่ได้จดทะเบียนภาษีมูลค่าเพิ่ม / The seller on this document is not VAT registered';
  end if;
  if coalesce(v_document #>> '{seller,taxId}', '') !~ '^[0-9]{13}$' then
    raise exception 'เอกสารต้องมีเลขประจำตัวผู้เสียภาษี 13 หลักของผู้ขาย / The document needs the seller''s 13-digit tax ID';
  end if;
  if v_invoice.debit_note_of is null then
    v_kind := 'INV';
  else
    v_kind := 'DBN';
    select o.number into v_reference from public.invoices o where o.org_id = p_org_id and o.id = v_invoice.debit_note_of;
  end if;
  v_issue := (v_document #>> '{document,issueDate}')::date;
  if v_issue is null then raise exception 'The issued document has no issue date'; end if;
  v_expected := format('[%s%s][%s][%s]%s', to_char(v_issue, 'DDMM'), (extract(year from v_issue)::integer + 543)::text,
    v_kind, v_number, case when v_reference is null then '' else '[' || v_reference || ']' end);
  if p_document_kind is distinct from v_kind or p_document_number is distinct from v_number
      or p_reference_number is distinct from v_reference or p_subject is distinct from v_expected then
    raise exception 'หัวข้ออีเมลไม่ตรงกับใบกำกับภาษีที่ออก / The subject does not match the issued tax invoice';
  end if;
  if v_recipient !~ '^[a-z0-9._%+-]+@[a-z0-9-]+(\.[a-z0-9-]+)+$' or length(v_recipient) > 254 then
    raise exception 'ระบุอีเมลผู้ซื้อ 1 อีเมล / Enter exactly one buyer email address';
  end if;
  if v_recipient in (v_settings.archive_email, v_settings.sender_email) then
    raise exception 'อีเมลผู้ซื้อต้องไม่ใช่อีเมลผู้ส่งหรืออีเมลสำเนาของระบบ / The buyer address must differ from the sender and archive copy';
  end if;

  if exists (select 1 from public.etax_email_deliveries d where d.org_id = p_org_id and d.invoice_id = p_invoice_id and d.status = 'sent') then
    raise exception 'ใบกำกับภาษีนี้ส่งผ่าน e-Tax by Email แล้ว / This tax invoice was already sent through e-Tax by Email';
  end if;
  -- A send whose result never came back is recorded as failed so it can be retried.
  update public.etax_email_deliveries d set status = 'failed', finished_at = now(), updated_at = now(),
    error_summary = 'ไม่ได้รับผลการส่ง / The send was interrupted before its result was recorded'
    where d.org_id = p_org_id and d.invoice_id = p_invoice_id and d.status = 'queued' and d.created_at < now() - interval '15 minutes';
  if exists (select 1 from public.etax_email_deliveries d where d.org_id = p_org_id and d.invoice_id = p_invoice_id and d.status = 'queued') then
    raise exception 'กำลังส่งใบกำกับภาษีนี้อยู่ / A send for this tax invoice is already in progress';
  end if;
  select coalesce(max(d.attempt), 0) + 1 into v_attempt from public.etax_email_deliveries d where d.org_id = p_org_id and d.invoice_id = p_invoice_id;

  insert into public.etax_email_deliveries(org_id, invoice_id, attempt, document_kind, document_number, reference_number, subject,
    recipient_email, sender_email, archive_email, attachment_name, attachment_sha256, attachment_bytes, created_by_id)
  values (p_org_id, p_invoice_id, v_attempt, v_kind, v_number, v_reference, v_expected,
    v_recipient, v_settings.sender_email, v_settings.archive_email, p_attachment_name, p_attachment_sha256, p_attachment_bytes, auth.uid())
  returning id into v_id;

  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
  values (p_org_id, auth.uid(), 'invoice', p_invoice_id, 'etax_email_queued',
    format('Queued e-Tax by Email for %s (attempt %s)', v_number, v_attempt),
    jsonb_build_object('delivery_id', v_id, 'attempt', v_attempt, 'subject', v_expected, 'recipient', v_recipient,
      'archive', v_settings.archive_email, 'attachment_sha256', p_attachment_sha256, 'attachment_bytes', p_attachment_bytes));

  return jsonb_build_object('id', v_id, 'attempt', v_attempt, 'subject', v_expected, 'senderEmail', v_settings.sender_email,
    'senderName', v_settings.sender_name, 'archiveEmail', v_settings.archive_email, 'recipientEmail', v_recipient);
end;
$$;
revoke all on function public.queue_etax_email_delivery(uuid,uuid,text,text,text,text,text,text,text,integer) from public, anon, service_role;
grant execute on function public.queue_etax_email_delivery(uuid,uuid,text,text,text,text,text,text,text,integer) to authenticated;

create function public.finish_etax_email_delivery(p_org_id uuid, p_delivery_id uuid, p_sent boolean, p_message_id text, p_error text)
returns boolean language plpgsql security definer set search_path = '' as $$
declare
  v_row public.etax_email_deliveries;
begin
  if p_org_id is null or not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins and accountants can send e-Tax by Email' using errcode = '42501';
  end if;
  perform private.require_module_action(p_org_id, 'finance', 'edit');
  if p_sent is null then raise exception 'Invalid delivery result' using errcode = '22023'; end if;
  update public.etax_email_deliveries d set
    status = case when p_sent then 'sent' else 'failed' end,
    finished_at = now(),
    updated_at = now(),
    message_id = case when p_sent then left(nullif(btrim(regexp_replace(coalesce(p_message_id, ''), '[[:cntrl:]]+', ' ', 'g')), ''), 300) end,
    error_summary = case when p_sent then null
      else coalesce(left(nullif(btrim(regexp_replace(coalesce(p_error, ''), '[[:cntrl:]]+', ' ', 'g')), ''), 500), 'ส่งไม่สำเร็จ / Delivery failed') end
    where d.org_id = p_org_id and d.id = p_delivery_id and d.status = 'queued' and d.created_by_id = auth.uid()
    returning * into v_row;
  if not found then return false; end if;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
  values (p_org_id, auth.uid(), 'invoice', v_row.invoice_id,
    case when p_sent then 'etax_email_sent' else 'etax_email_failed' end,
    format('e-Tax by Email %s for %s (attempt %s)', case when p_sent then 'sent' else 'failed' end, v_row.document_number, v_row.attempt),
    jsonb_build_object('delivery_id', v_row.id, 'attempt', v_row.attempt, 'recipient', v_row.recipient_email,
      'archive', v_row.archive_email, 'error', v_row.error_summary));
  return true;
end;
$$;
revoke all on function public.finish_etax_email_delivery(uuid,uuid,boolean,text,text) from public, anon, service_role;
grant execute on function public.finish_etax_email_delivery(uuid,uuid,boolean,text,text) to authenticated;

comment on table public.etax_email_settings is 'e-Tax by Email sender mailbox, archive copy recipient and declared eligibility. Not a Revenue Department approval.';
comment on table public.etax_email_deliveries is 'Per-document e-Tax by Email attempts: queued, sent or failed. Sent means the SMTP server accepted both recipients, not that the scheme timestamped the file.';
