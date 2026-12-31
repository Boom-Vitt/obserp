-- CRM operating sites use the org_sites key. The existing statutory home_branch policies
-- and the row-owner policies remain independent restrictions.
-- A single live assignment supplies the permission and both the selected and row
-- sites. Unbound grants can serve shared rows only. A neutral create without a
-- selection must be backed by an unbound grant on this module.
create function private.crm_site_allowed(p_org uuid,p_module text,p_site text,
  p_action text default 'access',p_unbound_only boolean default false)
returns boolean language sql stable security definer set search_path='' as $$
  with operating as materialized (select private.effective_operating_site(p_org) as site)
  select private.is_org_member(p_org) and exists (
    select from public.user_roles u
    join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
    join public.role_permissions a on a.role_key=u.role_key and a.permission_key=p_module||':access'
    join public.role_permissions g on g.role_key=u.role_key and g.permission_key=p_module||':'||p_action
    left join public.staff_role_bindings b on (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key)
    cross join operating o
    where u.org_id=p_org and u.user_id=(select auth.uid()) and (b.role_key is null or b.active)
      and (not p_unbound_only or b.role_key is null)
      and (o.site is null or b.role_key is null or o.site=any(b.site_codes))
      and (p_site is null or (p_site=any(b.site_codes) and p_site=coalesce(o.site,p_site))))
$$;
revoke all on function private.crm_site_allowed(uuid,text,text,text,boolean) from public,anon,service_role;
grant execute on function private.crm_site_allowed(uuid,text,text,text,boolean) to authenticated;

create function private.crm_row_visible(p_org uuid,p_module text,p_site text,p_owner uuid)
returns boolean language sql stable security invoker set search_path='' as $$
  select private.crm_site_allowed(p_org,p_module,p_site) and
    (p_owner is null or p_owner=(select auth.uid()) or private.crm_site_allowed(p_org,p_module,p_site,'approve'))
$$;
revoke all on function private.crm_row_visible(uuid,text,text,uuid) from public,anon,service_role;
grant execute on function private.crm_row_visible(uuid,text,text,uuid) to authenticated;

-- Direct authenticated inserts use the same selection as the native forms.
-- A signed site-bound role with multiple choices must name a site before creating.
create function private.guard_crm_site_write() returns trigger
language plpgsql security definer set search_path='' as $$
declare
  selected text := private.effective_operating_site(new.org_id);
  action text := case when tg_op='INSERT' then 'create' else 'edit' end;
begin
  if tg_op='INSERT' and new.site_code is null then new.site_code := selected; end if;
  if new.site_code is not null then
    if not private.crm_site_allowed(new.org_id,tg_table_name,new.site_code,action) then
      raise insufficient_privilege;
    end if;
  elsif tg_op='INSERT' or old.site_code is not null then
    if public.operating_site_choice(new.org_id) is not null or selected is not null
      or not private.crm_site_allowed(new.org_id,tg_table_name,null,action,true) then
      raise insufficient_privilege;
    end if;
  end if;
  return new;
end $$;
revoke all on function private.guard_crm_site_write() from public,anon,authenticated,service_role;
create trigger guard_crm_site_write before insert or update of site_code on public.clients
  for each row when (current_user='authenticated') execute function private.guard_crm_site_write();
create trigger guard_crm_site_write before insert or update of site_code on public.deals
  for each row when (current_user='authenticated') execute function private.guard_crm_site_write();

create policy clients_operating_site on public.clients as restrictive for all to authenticated
  using (private.crm_row_visible(org_id,'clients',site_code,owner));
create policy deals_operating_site on public.deals as restrictive for all to authenticated
  using (private.crm_row_visible(org_id,'deals',site_code,owner)
    and exists (select from public.clients c where (c.org_id,c.id)=(deals.org_id,deals.client_id)
      and private.crm_site_allowed(c.org_id,'deals',c.site_code)));
create policy contacts_operating_site on public.contacts as restrictive for all to authenticated
  using (exists (select from public.clients c where (c.org_id,c.id)=(contacts.org_id,contacts.client_id)));

-- Read parent rows as the caller so a missing or hidden parent cannot make its child shared.
create function private.crm_contact_at_site(p_org uuid,p_contact uuid,p_module text)
returns boolean language sql stable security invoker set search_path='' as $$
  select exists (select from public.contacts ct join public.clients c on (c.org_id,c.id)=(ct.org_id,ct.client_id)
    where (ct.org_id,ct.id)=(p_org,p_contact) and private.crm_site_allowed(c.org_id,p_module,c.site_code))
$$;
revoke all on function private.crm_contact_at_site(uuid,uuid,text) from public,anon,service_role;
grant execute on function private.crm_contact_at_site(uuid,uuid,text) to authenticated;

create policy inbox_threads_operating_site on public.inbox_threads as restrictive for all to authenticated
  using (private.crm_row_visible(org_id,'crm_inbox',site_code,assigned_to)
    and (contact_id is null or private.crm_contact_at_site(org_id,contact_id,'crm_inbox'))
    and (deal_id is null or exists (select from public.deals d where (d.org_id,d.id)=(inbox_threads.org_id,inbox_threads.deal_id)
      and private.crm_site_allowed(d.org_id,'crm_inbox',d.site_code))));
create policy telesale_queue_operating_site on public.telesale_queue as restrictive for all to authenticated
  using (private.crm_contact_at_site(org_id,contact_id,'telesale'));
create policy telesale_calls_operating_site on public.telesale_calls as restrictive for all to authenticated
  using (private.crm_site_allowed(org_id,'telesale',null)
    and (contact_id is null or private.crm_contact_at_site(org_id,contact_id,'telesale'))
    and (client_id is null or exists (select from public.clients c where (c.org_id,c.id)=(telesale_calls.org_id,telesale_calls.client_id)
      and private.crm_site_allowed(c.org_id,'telesale',c.site_code)))
    and (deal_id is null or exists (select from public.deals d where (d.org_id,d.id)=(telesale_calls.org_id,telesale_calls.deal_id)
      and private.crm_site_allowed(d.org_id,'telesale',d.site_code)))
    and (queue_id is null or exists (select from public.telesale_queue q where (q.org_id,q.id)=(telesale_calls.org_id,telesale_calls.queue_id))));

-- The definer-based matcher cannot rely on RLS to discard inaccessible contact or
-- thread evidence. Test each populated link separately, including the deal's client.
create function private.crm_thread_visible(t public.inbox_threads)
returns boolean language sql stable security invoker set search_path='' as $$
  select private.crm_row_visible(t.org_id,'crm_inbox',t.site_code,t.assigned_to)
    and (t.contact_id is null or exists (
      select from public.contacts ct join public.clients c on (c.org_id,c.id)=(ct.org_id,ct.client_id)
      where (ct.org_id,ct.id)=(t.org_id,t.contact_id)
        and private.crm_site_allowed(c.org_id,'crm_inbox',c.site_code)
        and private.crm_row_visible(c.org_id,'clients',c.site_code,c.owner)))
    and (t.deal_id is null or exists (
      select from public.deals d join public.clients c on (c.org_id,c.id)=(d.org_id,d.client_id)
      where (d.org_id,d.id)=(t.org_id,t.deal_id)
        and private.crm_row_visible(d.org_id,'deals',d.site_code,d.owner)
        and private.crm_row_visible(c.org_id,'clients',c.site_code,c.owner)))
$$;
revoke all on function private.crm_thread_visible(public.inbox_threads) from public,anon,authenticated,service_role;

-- Segment definitions remain organization-wide for callers with effective client access.
create or replace function private.customer_segments_access(p_org uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select coalesce(private.session_assurance_allowed() and private.is_org_member(p_org)
    and 'clients:access'=any(public.my_permissions(p_org))
    and private.crm_site_allowed(p_org,'clients',null),false)
$$;

create or replace function private.customer_segment_contacts(p_org uuid,p_criteria jsonb)
returns table(contact_id uuid,consented boolean)
language sql stable security definer set search_path='' as $$
  with f as (
    select array(select jsonb_array_elements_text(p_criteria->'tags')) as tags,
      (p_criteria->>'minPaidInvoices')::bigint as min_paid_invoices,
      (p_criteria->>'minPaidSatang')::bigint as min_paid_satang,
      (p_criteria->>'purchasedWithinDays')::integer as purchased_days,
      (p_criteria->>'activeWithinDays')::integer as active_days,
      (p_criteria->>'inactiveForDays')::integer as inactive_days
  ), paid as (
    select i.client_id,count(*) as invoices,sum(i.amount_satang) as satang,max(i.issue_date) as last_issue
    from public.invoices i where i.org_id=p_org and i.status='paid' group by i.client_id
  ), touched as (
    select coalesce(a.client_id,d.client_id) as client_id,max(a.created_at) as last_at
    from public.activities a left join public.deals d on d.org_id=a.org_id and d.id=a.deal_id
    where a.org_id=p_org and (a.deal_id is null or (
      private.crm_row_visible(d.org_id,'deals',d.site_code,d.owner)
      and exists(select from public.clients dc where (dc.org_id,dc.id)=(d.org_id,d.client_id)
        and private.crm_row_visible(dc.org_id,'clients',dc.site_code,dc.owner)))) group by 1
  )
  select c.id,
    exists(select 1 from public.privacy_consents pc
      where pc.org_id=p_org and pc.subject_id=c.id and pc.purpose='marketing' and pc.granted)
  from public.contacts c join public.clients cl on (cl.org_id,cl.id)=(c.org_id,c.client_id) cross join f
    left join paid on paid.client_id=c.client_id
    left join touched on touched.client_id=c.client_id
  where c.org_id=p_org and c.anonymised_at is null
    and private.crm_row_visible(cl.org_id,'clients',cl.site_code,cl.owner)
    and (cardinality(f.tags)=0 or exists(select 1 from unnest(c.tags) tag where lower(btrim(tag))=any(f.tags)) or exists(select 1 from public.inbox_threads t cross join unnest(t.tags) tag
      where t.org_id=p_org and t.contact_id=c.id and private.crm_thread_visible(t) and lower(btrim(tag))=any(f.tags)))
    and (f.min_paid_invoices is null or coalesce(paid.invoices,0)>=f.min_paid_invoices)
    and (f.min_paid_satang is null or coalesce(paid.satang,0)>=f.min_paid_satang)
    and (f.purchased_days is null or paid.last_issue>=current_date-f.purchased_days)
    and (f.active_days is null or touched.last_at>=now()-make_interval(days=>f.active_days))
    and (f.inactive_days is null or touched.last_at is null or touched.last_at<now()-make_interval(days=>f.inactive_days));
$$;
revoke all on function private.customer_segment_contacts(uuid,jsonb) from public,anon,authenticated,service_role;


create or replace function public.customer_segments_overview(p_org uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare result jsonb;
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  select jsonb_build_object(
    'segments',coalesce((select jsonb_agg(jsonb_build_object('id',s.id,'name',s.name,'criteria',s.criteria,
        'matched',n.matched,'consented',n.consented) order by lower(s.name),s.id)
      from public.customer_segments s cross join lateral (
        select count(*) as matched,count(*) filter(where m.consented) as consented
        from private.customer_segment_contacts(p_org,s.criteria) m) n
      where s.org_id=p_org),'[]'),
    'tags',coalesce((select jsonb_agg(tag order by tag) from (
      select distinct lower(btrim(raw)) as tag from (
        select unnest(t.tags) raw from public.inbox_threads t
          join public.contacts c on (c.org_id,c.id)=(t.org_id,t.contact_id)
          join public.clients cl on (cl.org_id,cl.id)=(c.org_id,c.client_id)
          where t.org_id=p_org and private.crm_row_visible(cl.org_id,'clients',cl.site_code,cl.owner)
            and private.crm_thread_visible(t)
        union all select unnest(c.tags) from public.contacts c
          join public.clients cl on (cl.org_id,cl.id)=(c.org_id,c.client_id)
          where c.org_id=p_org and c.anonymised_at is null and private.crm_row_visible(cl.org_id,'clients',cl.site_code,cl.owner)
      ) tags where btrim(raw)<>'' order by 1 limit 200) known),'[]')
  ) into result;
  return result;
end $$;

create or replace function public.inbox_suggest_contacts(p_org uuid,p_thread uuid)
returns table(id uuid,name text,email text,phone text,client_id uuid) language plpgsql stable security invoker set search_path='' as $$
begin
  if not private.inbox_access(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  if not ('clients:access'=any(public.my_permissions(p_org))) then return; end if;
  return query select distinct c.id,c.name,c.email,c.phone,c.client_id from public.contacts c
    join public.inbox_identities i on i.org_id=c.org_id and i.thread_id=p_thread
    join public.inbox_threads t on (t.org_id,t.id)=(i.org_id,i.thread_id)
    where c.org_id=p_org and ((nullif(btrim(i.email),'') is not null and lower(btrim(c.email))=lower(btrim(i.email)))
      or (length(private.inbox_phone(i.phone))>=8 and private.inbox_phone(c.phone)=private.inbox_phone(i.phone))) order by c.name,c.id limit 20;
end $$;
-- These list queries now execute against the same caller-visible source and result rows.
alter function public.inbox_suggest_threads(uuid,uuid) security invoker;
alter function public.inbox_threads_page(uuid,integer,boolean) security invoker;

create or replace function public.inbox_customer_context(p_org uuid,p_thread uuid)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare customer uuid; client uuid; permissions text[]; result jsonb;
begin
  if not private.inbox_access(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  select t.contact_id,c.client_id into customer,client from public.inbox_threads t
    left join public.contacts c on c.org_id=t.org_id and c.id=t.contact_id where t.org_id=p_org and t.id=p_thread and private.crm_thread_visible(t);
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
      select id,order_reference,status,created_at from public.inbox_threads t
      where private.crm_thread_visible(t) and org_id=p_org and contact_id=customer and order_reference is not null order by created_at desc,id desc limit 21) o),'[]') else '[]'::jsonb end,
    'invoices',case when client is not null and 'finance:access'=any(permissions) then coalesce((select jsonb_agg(i) from (
      select id,number,status,issue_date,amount_satang from public.invoices
      where org_id=p_org and client_id=client order by issue_date desc,id desc limit 21) i),'[]') else '[]'::jsonb end,
    'retention',coalesce((select jsonb_agg(jsonb_build_object('purpose',purpose,'days',days,'reviewRef',review_ref))
      from public.privacy_retention where org_id=p_org and purpose in ('crm_inbox_messages','crm_inbox_notes')),'[]')
  ) into result;
  return result;
end $$;
