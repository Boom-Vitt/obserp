create function public.customer_statement(p_org_id uuid, p_client_id uuid, p_as_of date)
returns jsonb language plpgsql stable security invoker set search_path = '' as $$
declare result jsonb; cutoff date := coalesce(p_as_of, (now() at time zone 'Asia/Bangkok')::date);
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only finance roles can read customer statements' using errcode = '42501';
  end if;
  if not isfinite(cutoff) or cutoff > (now() at time zone 'Asia/Bangkok')::date then
    raise exception 'Invalid statement date' using errcode = '22023';
  end if;
  select jsonb_build_object('clientName', c.name, 'asOf', cutoff, 'invoices', coalesce((
    select jsonb_agg(jsonb_build_object(
      'id', i.id, 'number', i.number, 'issueDate', i.issue_date, 'dueDate', i.due_date,
      'amountSatang', i.amount_satang, 'paidSatang', paid.satang,
      'creditedSatang', credit.satang, 'outstandingSatang', greatest(i.amount_satang-paid.satang-credit.satang,0)
    ) order by i.due_date nulls last, i.id)
    from public.invoices i
    cross join lateral (
      select coalesce(sum(a.amount_satang),0)::bigint satang
      from public.payment_allocations a join public.payments p on p.org_id=a.org_id and p.id=a.payment_id
      where a.org_id=i.org_id and a.invoice_id=i.id and p.verification_state='verified'
        and (p.paid_at at time zone 'Asia/Bangkok')::date<=cutoff
        and (a.created_at at time zone 'Asia/Bangkok')::date<=cutoff
    ) paid
    cross join lateral (
      select coalesce(sum(n.amount_satang),0)::bigint satang from public.credit_notes n
      where n.org_id=i.org_id and n.invoice_id=i.id and n.issue_date<=cutoff
    ) credit
    where i.org_id=c.org_id and i.client_id=c.id and i.status not in ('draft','cancelled')
      and i.issue_date<=cutoff
      and greatest(i.amount_satang-paid.satang-credit.satang,0)>0
  ), '[]'::jsonb)) into result from public.clients c where c.org_id=p_org_id and c.id=p_client_id;
  return result;
end;
$$;
revoke all on function public.customer_statement(uuid,uuid,date) from public,anon,service_role;
grant execute on function public.customer_statement(uuid,uuid,date) to authenticated;
create or replace function public.customer_statement(p_org_id uuid,p_client_id uuid)
returns jsonb language sql stable security invoker set search_path='' as $$
  select public.customer_statement(p_org_id,p_client_id,null);
$$;

alter table public.payment_reminder_deliveries
  drop constraint payment_reminder_deliveries_status_check,
  add constraint payment_reminder_deliveries_status_check check(status in ('claiming','sent','failed','retry','resolved')),
  add column attempts integer not null default 1 check(attempts between 1 and 3),
  add column first_attempt_at timestamptz,
  add column next_attempt_at timestamptz not null default now(),
  add column payload jsonb,
  add column reconciliation_reference text check(length(reconciliation_reference) between 10 and 200);
revoke select on public.payment_reminder_deliveries from authenticated;
grant select(id,org_id,invoice_id,client_id,stage,status,lang,scheduled_for,attempts,sent_at,created_at,updated_at,reconciliation_reference)
  on public.payment_reminder_deliveries to authenticated;

create function private.payment_reminder_eligible(p_org_id uuid)
returns table("invoiceId" uuid, number text, "clientId" uuid, "clientName" text, "dueDate" date,
  "outstandingSatang" bigint, email text, lang text, stage text, "scheduledFor" date)
language sql stable security definer set search_path='' as $function$
  select i.id,i.number,i.client_id,c.name,i.due_date,b.outstanding_satang,
    recipient.email,coalesce(p.preferred_lang,s.default_lang),stage.name,stage.scheduled_for
  from public.payment_reminder_settings s
  join public.invoices i on i.org_id=s.org_id
  join public.clients c on c.org_id=i.org_id and c.id=i.client_id
  join public.invoice_balances b on b.org_id=i.org_id and b.invoice_id=i.id
  left join public.customer_reminder_preferences p on p.org_id=i.org_id and p.client_id=i.client_id
  join lateral (
    select btrim(email) email from public.contacts
    where org_id=i.org_id and client_id=i.client_id and length(btrim(email)) between 3 and 320
      and btrim(email) ~ $email$^(?:[A-Za-z0-9_'+\-]+\.)*[A-Za-z0-9_'+\-]*[A-Za-z0-9_+-]@(?:[A-Za-z0-9][A-Za-z0-9\-]*\.)+[A-Za-z]{2,}$$email$
    order by created_at,id limit 1
  ) recipient on true
  join lateral (
    select name,scheduled_for from (values
      ('before_due',s.send_before_due,i.due_date-s.before_due_days),
      ('on_due',s.send_on_due,i.due_date),
      ('overdue',s.send_overdue,i.due_date+s.overdue_days)
    ) stages(name,enabled,scheduled_for)
    where enabled and scheduled_for<=(now() at time zone 'Asia/Bangkok')::date
      and (name<>'before_due' or i.due_date>(now() at time zone 'Asia/Bangkok')::date)
    order by scheduled_for desc limit 1
  ) stage on true
  where s.org_id=p_org_id and s.enabled and i.status not in ('draft','cancelled') and b.outstanding_satang>0
    and not coalesce(p.opted_out,false)
    and not(coalesce(p.paused,false) and p.paused_until is null)
    and (p.paused_until is null or p.paused_until<(now() at time zone 'Asia/Bangkok')::date);
$function$;
revoke all on function private.payment_reminder_eligible(uuid) from public,anon,authenticated,service_role;

create or replace function public.payment_reminder_candidates(p_org_id uuid)
returns jsonb language plpgsql security definer set search_path='' as $$
declare result jsonb;
begin
  update public.payment_reminder_deliveries set status='failed',lease_token=null,lease_until=null,
    last_error='Safe retry limit reached; reconcile provider records',updated_at=now()
    where org_id=p_org_id and status in ('retry','claiming') and (lease_until is null or lease_until<=now())
      and first_attempt_at is not null and (attempts>=3 or first_attempt_at<=now()-interval '23 hours');
  select coalesce(jsonb_agg(candidate),'[]'::jsonb) into result from (
    select e.* from private.payment_reminder_eligible(p_org_id) e
    left join public.payment_reminder_deliveries d on d.org_id=p_org_id and d.invoice_id=e."invoiceId" and d.stage=e.stage
    where d.id is null or (
      d.status in ('retry','claiming') and d.first_attempt_at>now()-interval '23 hours'
      and d.attempts<3 and d.next_attempt_at<=now() and (d.lease_until is null or d.lease_until<=now())
      and d.recipient_email=e.email and d.lang=e.lang
    ) order by e."scheduledFor",e."invoiceId",e.stage limit 100
  ) candidate;
  return result;
end;
$$;

create or replace function public.claim_payment_reminder_delivery(
  p_org_id uuid,p_invoice_id uuid,p_stage text,p_recipient_email text,p_lang text,p_scheduled_for date,p_lease_seconds integer default 180
) returns jsonb language plpgsql security definer set search_path='' as $$
declare e record; d public.payment_reminder_deliveries; token uuid:=gen_random_uuid();
begin
  if p_org_id is null or p_invoice_id is null or p_scheduled_for is null or not isfinite(p_scheduled_for)
    or p_stage is null or p_stage not in ('before_due','on_due','overdue') or p_lang is null or p_lang not in ('th','en')
    or p_lease_seconds is null or p_lease_seconds not between 10 and 900 then
    raise exception 'Invalid reminder claim' using errcode='22023';
  end if;
  perform 1 from public.invoices where org_id=p_org_id and id=p_invoice_id for update;
  select * into e from private.payment_reminder_eligible(p_org_id) eligible
    where eligible."invoiceId"=p_invoice_id and eligible.stage=p_stage and eligible."scheduledFor"=p_scheduled_for
      and eligible.email=p_recipient_email and eligible.lang=p_lang;
  if not found then return jsonb_build_object('claimed',false); end if;
  insert into public.payment_reminder_deliveries(org_id,invoice_id,client_id,stage,status,recipient_email,lang,scheduled_for,lease_until,lease_token,first_attempt_at)
    values(p_org_id,p_invoice_id,e."clientId",p_stage,'claiming',e.email,e.lang,p_scheduled_for,now()+make_interval(secs=>p_lease_seconds),token,now())
    on conflict(org_id,invoice_id,stage) do update set status='claiming',attempts=payment_reminder_deliveries.attempts+1,
      lease_token=token,lease_until=now()+make_interval(secs=>p_lease_seconds),updated_at=now()
    where payment_reminder_deliveries.status in ('retry','claiming')
      and payment_reminder_deliveries.first_attempt_at>now()-interval '23 hours'
      and payment_reminder_deliveries.attempts<3 and payment_reminder_deliveries.next_attempt_at<=now()
      and (payment_reminder_deliveries.lease_until is null or payment_reminder_deliveries.lease_until<=now())
      and payment_reminder_deliveries.recipient_email=e.email and payment_reminder_deliveries.lang=e.lang
    returning * into d;
  if not found then return jsonb_build_object('claimed',false); end if;
  return jsonb_build_object('claimed',true,'deliveryId',d.id,'leaseToken',token,'outstandingSatang',e."outstandingSatang",'hasPayload',d.payload is not null);
end;
$$;

create function public.prepare_payment_reminder_delivery(p_delivery_id uuid,p_lease_token uuid,p_payload jsonb)
returns jsonb language plpgsql security definer set search_path='' as $$
declare d public.payment_reminder_deliveries;
begin
  select * into d from public.payment_reminder_deliveries where id=p_delivery_id and lease_token=p_lease_token
    and status='claiming' and lease_until>now() and first_attempt_at>now()-interval '23 hours' for update;
  if not found then return null; end if;
  if not exists(select 1 from private.payment_reminder_eligible(d.org_id) e
    where e."invoiceId"=d.invoice_id and e.stage=d.stage and e.email=d.recipient_email and e.lang=d.lang) then
    update public.payment_reminder_deliveries set status='failed',lease_token=null,lease_until=null,
      last_error='Reminder eligibility changed; reconcile any earlier attempt',updated_at=now() where id=d.id;
    return null;
  end if;
  if d.payload is null then
    if p_payload is null or jsonb_typeof(p_payload)<>'object' or octet_length(p_payload::text)>200000
      or jsonb_typeof(p_payload->'from') is distinct from 'string'
      or jsonb_typeof(p_payload->'subject') is distinct from 'string'
      or jsonb_typeof(p_payload->'html') is distinct from 'string' then raise exception 'Invalid reminder payload'; end if;
    update public.payment_reminder_deliveries set payload=p_payload where id=d.id returning * into d;
  end if;
  return jsonb_build_object('to',d.recipient_email,'payload',d.payload);
end;
$$;
revoke all on function public.prepare_payment_reminder_delivery(uuid,uuid,jsonb) from public,anon,authenticated;
grant execute on function public.prepare_payment_reminder_delivery(uuid,uuid,jsonb) to service_role;

create or replace function public.finish_payment_reminder_delivery(p_delivery_id uuid,p_lease_token uuid,p_provider_message_id text default null,p_error text default null)
returns boolean language plpgsql security definer set search_path='' as $$
declare d public.payment_reminder_deliveries;
begin
  update public.payment_reminder_deliveries set
    status=case when p_error is null then 'sent'
      when attempts<3 and first_attempt_at>now()-interval '23 hours' then 'retry' else 'failed' end,
    sent_at=case when p_error is null then now() else null end,
    provider_message_id=case when p_error is null then left(p_provider_message_id,200) else provider_message_id end,
    last_error=case when p_error is null then null else 'Delivery unsuccessful or uncertain; reconcile provider records' end,
    next_attempt_at=now()+interval '10 minutes',lease_until=null,lease_token=null,updated_at=now()
    where id=p_delivery_id and lease_token=p_lease_token and status='claiming' returning * into d;
  if not found then return false; end if;
  if d.status='sent' then
    insert into public.audit_log(org_id,entity,entity_id,action,summary,meta)
      values(d.org_id,'invoice',d.invoice_id,'payment_reminder_sent','Sent scheduled payment reminder',jsonb_build_object('stage',d.stage,'attempts',d.attempts));
  end if;
  return true;
end;
$$;

create function public.reconcile_payment_reminder_delivery(p_org_id uuid,p_delivery_id uuid,p_outcome text,p_reference text)
returns boolean language plpgsql security definer set search_path='' as $$
declare d public.payment_reminder_deliveries;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Finance access required' using errcode='42501'; end if;
  if p_outcome is null or p_outcome not in ('sent','resolved') or p_reference is null or length(btrim(p_reference)) not between 10 and 200 then
    raise exception 'Provider evidence reference required' using errcode='22023';
  end if;
  update public.payment_reminder_deliveries set status=p_outcome,reconciliation_reference=btrim(p_reference),
    sent_at=case when p_outcome='sent' then coalesce(sent_at,now()) else null end,
    lease_token=null,lease_until=null,updated_at=now()
    where org_id=p_org_id and id=p_delivery_id and status in ('claiming','retry','failed')
      and (lease_until is null or lease_until<=now()) returning * into d;
  if not found then return false; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'invoice',d.invoice_id,'payment_reminder_reconciled','Reconciled reminder provider outcome',
      jsonb_build_object('delivery_id',d.id,'outcome',p_outcome,'reference',btrim(p_reference)));
  return true;
end;
$$;
revoke all on function public.reconcile_payment_reminder_delivery(uuid,uuid,text,text) from public,anon,service_role;
grant execute on function public.reconcile_payment_reminder_delivery(uuid,uuid,text,text) to authenticated;

create function public.set_public_reminder_preference(p_org_id uuid,p_client_id uuid,p_action text)
returns boolean language plpgsql security definer set search_path='' as $$
begin
  if p_action is null or p_action not in ('opt_out','pause','resume') then raise exception 'Invalid reminder preference'; end if;
  if not exists(select 1 from public.clients where org_id=p_org_id and id=p_client_id) then return false; end if;
  insert into public.customer_reminder_preferences(org_id,client_id,opted_out,paused,paused_until)
    values(p_org_id,p_client_id,p_action='opt_out',p_action='pause',null)
    on conflict(org_id,client_id) do update set opted_out=excluded.opted_out,paused=excluded.paused,
      paused_until=null,updated_by_id=null,updated_at=now();
  insert into public.audit_log(org_id,entity,entity_id,action,summary,meta)
    values(p_org_id,'client',p_client_id,'reminder_preference_updated','Customer changed reminder preference',jsonb_build_object('preference',p_action,'source','signed_link'));
  return true;
end;
$$;
revoke all on function public.set_public_reminder_preference(uuid,uuid,text) from public,anon,authenticated;
grant execute on function public.set_public_reminder_preference(uuid,uuid,text) to service_role;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select table_name,column_name,case when column_name='payload' then 'sensitive' else 'internal' end,
  case when column_name='payload' then 'unverified' else 'metadata' end,column_name='payload'
from information_schema.columns where table_schema='public' and table_name='payment_reminder_deliveries'
  and column_name in ('attempts','first_attempt_at','next_attempt_at','payload','reconciliation_reference') on conflict do nothing;
