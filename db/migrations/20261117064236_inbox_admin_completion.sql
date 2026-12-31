alter table public.inbox_threads
  add column assigned_department_id uuid,
  add column order_reference text check(length(order_reference) between 1 and 100),
  add foreign key(org_id,assigned_department_id) references public.org_departments(org_id,id) on delete set null (assigned_department_id);
create index inbox_threads_department on public.inbox_threads(org_id,assigned_department_id);
alter table public.inbox_messages add column erased_at timestamptz;
alter table public.inbox_notes add column erased_at timestamptz;

create function private.inbox_access(p_org uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select private.inbox_agent(p_org) and 'crm_inbox:access'=any(public.my_permissions(p_org));
$$;
revoke all on function private.inbox_access(uuid) from public,anon,service_role,bbn_inbox_worker;
grant execute on function private.inbox_access(uuid) to authenticated;

create function public.set_inbox_routing(p_org uuid,p_thread uuid,p_data jsonb)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.inbox_access(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  if p_data is null or jsonb_typeof(p_data)<>'object' or p_data='{}'::jsonb
    or exists(select 1 from jsonb_object_keys(p_data) k where k not in ('department_id','order_reference'))
    or (p_data ? 'department_id' and jsonb_typeof(p_data->'department_id') not in ('null','string'))
    or (p_data ? 'order_reference' and (jsonb_typeof(p_data->'order_reference')<>'string' or length(btrim(p_data->>'order_reference'))>100)) then
    raise exception 'Invalid routing' using errcode='22023';
  end if;
  update public.inbox_threads set
    assigned_department_id=case when p_data ? 'department_id' then (p_data->>'department_id')::uuid else assigned_department_id end,
    order_reference=case when p_data ? 'order_reference' then nullif(btrim(p_data->>'order_reference'),'') else order_reference end,updated_at=now()
    where org_id=p_org and id=p_thread;
  if not found then raise exception 'Thread unavailable' using errcode='P0002'; end if;
end $$;

create function public.inbox_threads_page(p_org uuid,p_offset integer default 0,p_breached boolean default false)
returns setof public.inbox_threads language plpgsql stable security definer set search_path='' as $$
begin
  if not private.inbox_access(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  if p_offset is null or p_offset<0 or p_offset>1000000 then raise exception 'Invalid page' using errcode='22023'; end if;
  return query select t.* from public.inbox_threads t where t.org_id=p_org and
    (not p_breached or exists(select 1 from public.inbox_sla_status(p_org) s where s.thread_id=t.id and s.breached))
    order by t.updated_at desc,t.id desc offset p_offset limit 101;
end $$;

create function public.inbox_customer_context(p_org uuid,p_thread uuid)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare customer uuid; client uuid; permissions text[]; result jsonb;
begin
  if not private.inbox_access(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  select t.contact_id,c.client_id into customer,client from public.inbox_threads t
    left join public.contacts c on c.org_id=t.org_id and c.id=t.contact_id where t.org_id=p_org and t.id=p_thread;
  if p_thread is not null and not found then raise exception 'Thread unavailable' using errcode='P0002'; end if;
  permissions:=public.my_permissions(p_org);
  select jsonb_build_object(
    'canViewCustomer','clients:access'=any(permissions),
    'canViewInvoices','finance:access'=any(permissions),
    'marketing',case when 'clients:access'=any(permissions) then
      (select case when granted then 'granted' else 'withdrawn' end from public.privacy_consents
        where org_id=p_org and subject_id=customer and purpose='marketing') else null end,
    'consentChangedAt',case when 'clients:access'=any(permissions) then
      (select changed_at from public.privacy_consents where org_id=p_org and subject_id=customer and purpose='marketing') else null end,
    'orders',case when customer is not null and 'clients:access'=any(permissions) then coalesce((select jsonb_agg(o) from (
      select id,order_reference,status,created_at from public.inbox_threads
      where org_id=p_org and contact_id=customer and order_reference is not null order by created_at desc,id desc limit 21) o),'[]') else '[]'::jsonb end,
    'invoices',case when client is not null and 'finance:access'=any(permissions) then coalesce((select jsonb_agg(i) from (
      select id,number,status,issue_date,amount_satang from public.invoices
      where org_id=p_org and client_id=client order by issue_date desc,id desc limit 21) i),'[]') else '[]'::jsonb end,
    'retention',coalesce((select jsonb_agg(jsonb_build_object('purpose',purpose,'days',days,'reviewRef',review_ref))
      from public.privacy_retention where org_id=p_org and purpose in ('crm_inbox_messages','crm_inbox_notes')),'[]')
  ) into result;
  return result;
end $$;

create function public.save_inbox_retention(p_org uuid,p_messages integer,p_notes integer,p_review text)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.inbox_access(p_org) or not private.is_org_staff(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  perform public.privacy_command(p_org,'retention',jsonb_build_object('purpose','crm_inbox_messages','days',p_messages,'healthReviewed',false,'reviewRef',p_review));
  perform public.privacy_command(p_org,'retention',jsonb_build_object('purpose','crm_inbox_notes','days',p_notes,'healthReviewed',false,'reviewRef',p_review));
end $$;

create function private.inbox_content_current(p_org uuid,p_created timestamptz,p_erased timestamptz,p_purpose text)
returns boolean language sql stable security definer set search_path='' as $$
  select p_erased is not null or not exists(select 1 from public.privacy_retention
    where org_id=p_org and purpose=p_purpose and p_created<=now()-make_interval(days=>days));
$$;
revoke all on function private.inbox_content_current(uuid,timestamptz,timestamptz,text) from public,anon,service_role,bbn_inbox_worker;
grant execute on function private.inbox_content_current(uuid,timestamptz,timestamptz,text) to authenticated;
create policy inbox_message_retention on public.inbox_messages as restrictive for select to authenticated
  using(private.inbox_content_current(org_id,created_at,erased_at,'crm_inbox_messages'));
create policy inbox_note_retention on public.inbox_notes as restrictive for select to authenticated
  using(private.inbox_content_current(org_id,created_at,erased_at,'crm_inbox_notes'));

create function public.purge_inbox_content() returns integer
language plpgsql security definer set search_path='' as $$
declare removed integer; notes_removed integer;
begin
  update public.inbox_messages m set body='',erased_at=now() where m.id in (
    select m.id from public.inbox_messages m join public.privacy_retention r on r.org_id=m.org_id and r.purpose='crm_inbox_messages'
    where m.erased_at is null and m.created_at<=now()-make_interval(days=>r.days) order by m.created_at,m.id limit 1000 for update of m skip locked);
  get diagnostics removed=row_count;
  update public.inbox_notes n set body='[Content removed]',erased_at=now() where n.id in (
    select n.id from public.inbox_notes n join public.privacy_retention r on r.org_id=n.org_id and r.purpose='crm_inbox_notes'
    where n.erased_at is null and n.created_at<=now()-make_interval(days=>r.days) order by n.created_at,n.id limit 1000 for update of n skip locked);
  get diagnostics notes_removed=row_count;
  return removed+notes_removed;
end $$;
revoke all on function public.purge_inbox_content() from public,anon,authenticated,service_role;
grant execute on function public.purge_inbox_content() to bbn_inbox_worker;
create or replace function public.purge_inbox_raw_events() returns integer
language plpgsql security definer set search_path='' as $$
declare removed integer;
begin
  delete from public.inbox_raw_events where id in(select id from public.inbox_raw_events where expires_at<=now() order by expires_at limit 10000);
  get diagnostics removed=row_count;
  delete from public.inbox_oauth_states where id in(select id from public.inbox_oauth_states where expires_at<=now() order by expires_at limit 10000);
  perform public.purge_inbox_content();
  return removed;
end $$;
revoke all on function public.set_inbox_routing(uuid,uuid,jsonb),public.inbox_threads_page(uuid,integer,boolean),
  public.inbox_customer_context(uuid,uuid),public.save_inbox_retention(uuid,integer,integer,text) from public,anon,service_role,bbn_inbox_worker;
grant execute on function public.set_inbox_routing(uuid,uuid,jsonb),public.inbox_threads_page(uuid,integer,boolean),
  public.inbox_customer_context(uuid,uuid),public.save_inbox_retention(uuid,integer,integer,text) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('inbox_threads','assigned_department_id','internal','unverified',true),
  ('inbox_threads','order_reference','personal','unverified',true),
  ('inbox_messages','erased_at','internal','metadata',true),
  ('inbox_notes','erased_at','internal','metadata',true);
