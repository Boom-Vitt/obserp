-- Purchase requisitions (#306). Members raise a request with lines, a budget line and a justification.
-- The purchase approval threshold (org_settings.purchase_approval_threshold_satang, the same one purchase
-- orders use) decides whether an owner/admin must approve before a purchase manager converts lines into
-- a purchase order. Converted purchase lines keep a reference to their requisition line. All writes go
-- through the commands below; members only read the tables.

-- Action grants for the new module; view access is seeded in 20261201170000_requisitions_access_seed.sql.
insert into public.permissions(key,name_en,name_th)
select 'requisitions:'||a.key,'Purchase requisitions · '||a.en,'ใบขอซื้อ · '||a.th
from (values ('create','Create','สร้าง'),('edit','Edit','แก้ไข'),('approve','Approve','อนุมัติ'),('delete','Delete','ลบ')) a(key,en,th)
on conflict do nothing;
insert into public.role_permissions(role_key,permission_key)
select rp.role_key,'requisitions:'||a.key
from public.role_permissions rp join public.roles r on r.key=rp.role_key and r.org_id is null
cross join (values ('create'),('edit'),('approve'),('delete')) a(key)
where rp.permission_key='requisitions:access' on conflict do nothing;

create table public.purchase_requisitions (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  number text not null,
  title text not null check(length(btrim(title)) between 1 and 200),
  justification text not null check(length(btrim(justification)) between 1 and 4000),
  budget_line text check(length(btrim(budget_line)) between 1 and 200),
  needed_by date check(isfinite(needed_by)),
  status text not null default 'draft' check(status in ('draft','submitted','approved','rejected','converted')),
  requested_by uuid references auth.users(id) on delete set null,
  submitted_at timestamptz,
  approved_by uuid references auth.users(id) on delete set null,
  approved_at timestamptz,
  rejected_by uuid references auth.users(id) on delete set null,
  rejected_at timestamptz,
  rejection_note text check(length(rejection_note) between 1 and 2000),
  -- Status history, appended by the commands: {status, at, by, note?, approval_required?, purchase_order_id?, ...}.
  history jsonb not null default '[]'::jsonb check(jsonb_typeof(history)='array'),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique(org_id,id),
  unique(org_id,number)
);
create table public.purchase_requisition_items (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  requisition_id uuid not null,
  description text not null check(length(btrim(description)) between 1 and 4000),
  quantity numeric(12,3) not null check(quantity>0 and quantity<>'NaN'::numeric),
  unit text not null default 'piece' check(length(btrim(unit)) between 1 and 40),
  estimated_unit_cost_satang bigint not null check(estimated_unit_cost_satang between 0 and 9007199254740991),
  position integer not null default 0 check(position>=0),
  unique(org_id,id),
  foreign key(org_id,requisition_id) references public.purchase_requisitions(org_id,id) on delete cascade,
  check(round(quantity*estimated_unit_cost_satang)<=9007199254740991)
);
create index purchase_requisitions_org_created_idx on public.purchase_requisitions(org_id,created_at desc);
create index purchase_requisitions_requested_by_fk_idx on public.purchase_requisitions(requested_by);
create index purchase_requisitions_approved_by_fk_idx on public.purchase_requisitions(approved_by);
create index purchase_requisitions_rejected_by_fk_idx on public.purchase_requisitions(rejected_by);
create index purchase_requisition_items_requisition_idx on public.purchase_requisition_items(org_id,requisition_id,position);

-- Traceability: a purchase line points at the requisition line it came from; each requisition line converts once.
alter table public.purchase_order_items add column requisition_item_id uuid,
  add constraint purchase_order_items_requisition_item_fkey foreign key(org_id,requisition_item_id) references public.purchase_requisition_items(org_id,id);
create unique index purchase_order_items_requisition_item_key on public.purchase_order_items(org_id,requisition_item_id) where requisition_item_id is not null;
create function private.guard_requisition_link()
returns trigger language plpgsql set search_path='' as $$
begin
  if current_user='authenticated' and new.requisition_item_id is not null then raise exception 'Use the requisition conversion command'; end if;
  return new;
end;
$$;
revoke all on function private.guard_requisition_link() from public,anon,authenticated,service_role;
create trigger guard_requisition_link before insert or update of requisition_item_id on public.purchase_order_items
  for each row execute function private.guard_requisition_link();

do $$ declare t text; begin
  foreach t in array array['purchase_requisitions','purchase_requisition_items'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated',t);
    execute format('grant select on public.%I to authenticated',t);
    execute format('create policy tenant_read on public.%I for select to authenticated using(private.is_org_member(org_id))',t);
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()))',t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using(private.has_any_module(org_id,''{requisitions}''::text[]))',t);
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check(private.has_any_module(org_id,''{requisitions}''::text[]))',t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using(private.has_any_module(org_id,''{requisitions}''::text[])) with check(private.has_any_module(org_id,''{requisitions}''::text[]))',t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using(private.has_any_module(org_id,''{requisitions}''::text[]))',t);
    execute format('create policy module_view on public.%I as restrictive for select to authenticated using(private.has_module_action(org_id,''requisitions'',''access''))',t);
    execute format('create trigger guard_tenant_identity before update on public.%I for each row execute function private.guard_tenant_identity()',t);
    execute format('create trigger guard_module_action before insert or update or delete on public.%I for each row execute function private.guard_module_action()',t);
  end loop;
end $$;
create trigger set_updated_at before update on public.purchase_requisitions for each row execute function public.set_updated_at();
insert into private.guardrail_table_rules values
  ('public','purchase_requisitions','module','{requisitions}','{requisitions}','Requisition headers; members write through the requisition commands'),
  ('public','purchase_requisition_items','module','{requisitions}','{requisitions}','Requisition lines; members write through the requisition commands');

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,case c.relname when 'purchase_requisitions' then 'personal' else 'internal' end,'unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r' and c.relname in ('purchase_requisitions','purchase_requisition_items') on conflict do nothing;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
values ('purchase_order_items','requisition_item_id','internal','unverified',true) on conflict do nothing;

-- Same rule as purchase confirmation: approval is needed when a threshold is set and the total exceeds it.
create function private.requisition_needs_approval(p_org_id uuid,p_requisition_id uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select coalesce((select sum(round(i.quantity*i.estimated_unit_cost_satang)) from public.purchase_requisition_items i
      where i.org_id=p_org_id and i.requisition_id=p_requisition_id)
    >(select s.purchase_approval_threshold_satang from public.org_settings s where s.org_id=p_org_id),false);
$$;
revoke all on function private.requisition_needs_approval(uuid,uuid) from public,anon,authenticated,service_role;

create function public.save_purchase_requisition(p_org_id uuid,p_requisition_id uuid,p_title text,p_justification text,
  p_budget_line text,p_needed_by date,p_lines jsonb)
returns uuid language plpgsql security definer set search_path='' as $$
declare req public.purchase_requisitions; counter bigint; num text; yr integer:=extract(year from current_date); line jsonb; pos integer:=0;
begin
  perform private.require_module_action(p_org_id,'requisitions',case when p_requisition_id is null then 'create' else 'edit' end);
  if p_lines is null or jsonb_typeof(p_lines)<>'array' or jsonb_array_length(p_lines) not between 1 and 200 then
    raise exception 'Add between 1 and 200 requisition lines';
  end if;
  if p_requisition_id is null then
    loop
      insert into public.document_counters(org_id,kind,year,value) values(p_org_id,'PR',yr,1)
        on conflict(org_id,kind,year) do update set value=document_counters.value+1 returning value into counter;
      num:='PR-'||yr::text||'-'||lpad(counter::text,greatest(3,length(counter::text)),'0');
      exit when not exists(select 1 from public.purchase_requisitions where org_id=p_org_id and number=num);
    end loop;
    insert into public.purchase_requisitions(org_id,number,title,justification,budget_line,needed_by,requested_by,history)
      values(p_org_id,num,btrim(p_title),btrim(p_justification),nullif(btrim(p_budget_line),''),p_needed_by,auth.uid(),
        jsonb_build_array(jsonb_build_object('status','draft','at',now(),'by',auth.uid())))
      returning * into req;
  else
    select * into req from public.purchase_requisitions where org_id=p_org_id and id=p_requisition_id for no key update;
    if not found then raise exception 'Requisition unavailable'; end if;
    if req.status not in ('draft','rejected') then raise exception 'Only draft or rejected requisitions are editable'; end if;
    if req.requested_by is distinct from auth.uid() and not private.is_org_staff(p_org_id) then
      raise exception 'Only the requester or an owner/admin may change this requisition';
    end if;
    update public.purchase_requisitions set title=btrim(p_title),justification=btrim(p_justification),
      budget_line=nullif(btrim(p_budget_line),''),needed_by=p_needed_by where org_id=p_org_id and id=req.id;
    delete from public.purchase_requisition_items where org_id=p_org_id and requisition_id=req.id;
  end if;
  for line in select value from jsonb_array_elements(p_lines) loop
    if jsonb_typeof(line)<>'object' then raise exception 'Invalid requisition line'; end if;
    insert into public.purchase_requisition_items(org_id,requisition_id,description,quantity,unit,estimated_unit_cost_satang,position)
      values(p_org_id,req.id,btrim(line->>'description'),(line->>'quantity')::numeric,
        coalesce(nullif(btrim(line->>'unit'),''),'piece'),(line->>'estimated_unit_cost_satang')::bigint,pos);
    pos:=pos+1;
  end loop;
  if (select sum(round(quantity*estimated_unit_cost_satang)) from public.purchase_requisition_items
      where org_id=p_org_id and requisition_id=req.id)>9007199254740991 then
    raise exception 'Requisition total exceeds safe satang bounds';
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'purchase_requisition',req.id,case when p_requisition_id is null then 'created' else 'updated' end,
      case when p_requisition_id is null then 'Created' else 'Updated' end||' purchase requisition '||req.number);
  return req.id;
end;
$$;

create function public.submit_purchase_requisition(p_org_id uuid,p_requisition_id uuid)
returns boolean language plpgsql security definer set search_path='' as $$
declare req public.purchase_requisitions; needs boolean;
begin
  perform private.require_module_action(p_org_id,'requisitions','edit');
  select * into req from public.purchase_requisitions where org_id=p_org_id and id=p_requisition_id for no key update;
  if not found then raise exception 'Requisition unavailable'; end if;
  if req.status not in ('draft','rejected') then raise exception 'Only draft or rejected requisitions can be submitted'; end if;
  if req.requested_by is distinct from auth.uid() and not private.is_org_staff(p_org_id) then
    raise exception 'Only the requester or an owner/admin may change this requisition';
  end if;
  if not exists(select 1 from public.purchase_requisition_items where org_id=p_org_id and requisition_id=req.id) then
    raise exception 'Add requisition lines first';
  end if;
  needs:=private.requisition_needs_approval(p_org_id,req.id);
  update public.purchase_requisitions set status='submitted',submitted_at=now(),rejected_by=null,rejected_at=null,rejection_note=null,
    history=history||jsonb_build_array(jsonb_build_object('status','submitted','at',now(),'by',auth.uid(),'approval_required',needs))
    where org_id=p_org_id and id=req.id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'purchase_requisition',req.id,'submitted','Submitted purchase requisition '||req.number);
  return needs;
end;
$$;

create function public.decide_purchase_requisition(p_org_id uuid,p_requisition_id uuid,p_decision text,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare req public.purchase_requisitions; note text:=nullif(btrim(p_note),'');
begin
  perform private.require_module_action(p_org_id,'requisitions','approve');
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may approve requisitions'; end if;
  if p_decision is null or p_decision not in ('approve','reject') then raise exception 'Invalid requisition decision'; end if;
  if length(note)>2000 then raise exception 'Enter a reason of up to 2,000 characters'; end if;
  select * into req from public.purchase_requisitions where org_id=p_org_id and id=p_requisition_id for no key update;
  if not found or req.status<>'submitted' then raise exception 'Submitted requisition required'; end if;
  if p_decision='reject' then
    if note is null then raise exception 'Enter a rejection reason'; end if;
    if exists(select 1 from public.purchase_order_items p join public.purchase_requisition_items i on i.org_id=p.org_id and i.id=p.requisition_item_id
        where i.org_id=p_org_id and i.requisition_id=req.id) then
      raise exception 'Requisitions with converted lines cannot be rejected';
    end if;
    update public.purchase_requisitions set status='rejected',rejected_by=auth.uid(),rejected_at=now(),rejection_note=note,
      history=history||jsonb_build_array(jsonb_build_object('status','rejected','at',now(),'by',auth.uid(),'note',note))
      where org_id=p_org_id and id=req.id;
  else
    update public.purchase_requisitions set status='approved',approved_by=auth.uid(),approved_at=now(),
      history=history||jsonb_build_array(jsonb_strip_nulls(jsonb_build_object('status','approved','at',now(),'by',auth.uid(),'note',note)))
      where org_id=p_org_id and id=req.id;
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'purchase_requisition',req.id,case p_decision when 'approve' then 'approved' else 'rejected' end,
      case p_decision when 'approve' then 'Approved' else 'Rejected' end||' purchase requisition '||req.number||coalesce(': '||note,''));
end;
$$;

-- Converts the chosen (default: every remaining) lines into one new draft purchase order for the vendor.
create function public.convert_purchase_requisition(p_org_id uuid,p_requisition_id uuid,p_vendor_id uuid,p_item_ids uuid[] default null)
returns uuid language plpgsql security definer set search_path='' as $$
declare req public.purchase_requisitions; picked uuid[]; order_id uuid; order_number text; next_status text;
begin
  perform private.require_module_action(p_org_id,'requisitions','edit');
  perform private.require_module_action(p_org_id,'purchases','create');
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may manage purchases'; end if;
  select * into req from public.purchase_requisitions where org_id=p_org_id and id=p_requisition_id for no key update;
  if not found then raise exception 'Requisition unavailable'; end if;
  if not (req.status='approved' or (req.status='submitted' and not private.requisition_needs_approval(p_org_id,req.id))) then
    raise exception 'Owner/admin approval required before conversion';
  end if;
  select coalesce(array_agg(i.id order by i.position,i.id),'{}') into picked from public.purchase_requisition_items i
    where i.org_id=p_org_id and i.requisition_id=req.id and (p_item_ids is null or i.id=any(p_item_ids))
      and not exists(select 1 from public.purchase_order_items p where p.org_id=p_org_id and p.requisition_item_id=i.id);
  if cardinality(picked)=0 or (p_item_ids is not null and cardinality(picked)<>(select count(distinct x) from unnest(p_item_ids) x)) then
    raise exception 'Choose lines of this requisition that are not yet converted';
  end if;
  order_id:=public.create_purchase_order(p_org_id,p_vendor_id,current_date,req.needed_by,'From requisition '||req.number||': '||req.title);
  insert into public.purchase_order_items(org_id,purchase_order_id,description,quantity,unit,unit_cost_satang,position,requisition_item_id)
    select p_org_id,order_id,i.description,i.quantity,i.unit,i.estimated_unit_cost_satang,i.position,i.id
    from public.purchase_requisition_items i where i.org_id=p_org_id and i.id=any(picked);
  select number into order_number from public.purchase_orders where org_id=p_org_id and id=order_id;
  next_status:=case when exists(select 1 from public.purchase_requisition_items i where i.org_id=p_org_id and i.requisition_id=req.id
      and not exists(select 1 from public.purchase_order_items p where p.org_id=p_org_id and p.requisition_item_id=i.id)) then req.status else 'converted' end;
  update public.purchase_requisitions set status=next_status,
    history=history||jsonb_build_array(jsonb_build_object('status',next_status,'at',now(),'by',auth.uid(),
      'purchase_order_id',order_id,'purchase_order_number',order_number,'lines',cardinality(picked)))
    where org_id=p_org_id and id=req.id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'purchase_requisition',req.id,'converted','Converted purchase requisition '||req.number||' to '||order_number,
      jsonb_build_object('purchaseOrderId',order_id,'lines',cardinality(picked)));
  return order_id;
end;
$$;

revoke all on function public.save_purchase_requisition(uuid,uuid,text,text,text,date,jsonb) from public,anon;
revoke all on function public.submit_purchase_requisition(uuid,uuid) from public,anon;
revoke all on function public.decide_purchase_requisition(uuid,uuid,text,text) from public,anon;
revoke all on function public.convert_purchase_requisition(uuid,uuid,uuid,uuid[]) from public,anon;
grant execute on function public.save_purchase_requisition(uuid,uuid,text,text,text,date,jsonb) to authenticated;
grant execute on function public.submit_purchase_requisition(uuid,uuid) to authenticated;
grant execute on function public.decide_purchase_requisition(uuid,uuid,text,text) to authenticated;
grant execute on function public.convert_purchase_requisition(uuid,uuid,uuid,uuid[]) to authenticated;
