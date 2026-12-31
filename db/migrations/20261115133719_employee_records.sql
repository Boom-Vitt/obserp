create table public.hr_employee_records (
  org_id uuid not null,
  employee_id uuid not null,
  position text not null check(length(btrim(position)) between 1 and 120),
  department text not null check(length(btrim(department)) between 1 and 120),
  probation_end date check(isfinite(probation_end) and extract(year from probation_end) between 2000 and 9999),
  contract_end date check(isfinite(contract_end) and extract(year from contract_end) between 2000 and 9999),
  updated_at timestamptz not null default now(),
  primary key(org_id,employee_id),
  foreign key(org_id,employee_id) references public.hr_ssf_employees(org_id,id),
  check(probation_end is null or contract_end is null or probation_end<=contract_end)
);
create table public.hr_employee_documents (
  org_id uuid not null,
  id uuid not null,
  employee_id uuid not null,
  metadata text not null check(octet_length(metadata)<=65536 and metadata ~ '^p1\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'),
  ciphertext text not null check(octet_length(ciphertext)<=1400000 and ciphertext ~ '^p2\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'),
  created_at timestamptz not null default now(),
  primary key(org_id,id),
  foreign key(org_id,employee_id) references public.hr_ssf_employees(org_id,id)
);
create index hr_employee_documents_employee_idx on public.hr_employee_documents(org_id,employee_id);
alter table public.hr_employee_records enable row level security;
alter table public.hr_employee_records force row level security;
alter table public.hr_employee_documents enable row level security;
alter table public.hr_employee_documents force row level security;
create policy hr_employee_records_rpc_only on public.hr_employee_records for all to authenticated using(false) with check(false);
create policy hr_employee_documents_rpc_only on public.hr_employee_documents for all to authenticated using(false) with check(false);
revoke all on public.hr_employee_records,public.hr_employee_documents from public,anon,authenticated,service_role;

create policy hr_employee_audit_trusted on public.audit_log as restrictive for insert to authenticated
  with check(entity not in ('hr_employee','hr_employee_document'));

create function public.hr_employee_command(p_org uuid,p_command text,p_data jsonb default '{}')
returns jsonb language plpgsql security definer set search_path='' as $$
declare
  employee uuid;
  hired date;
  probation date;
  ending date;
  document public.hr_employee_documents;
  result jsonb;
begin
  if not private.hr_ssf_manager(p_org) then raise exception 'HR administrator access required' using errcode='42501'; end if;
  if p_command='list' then
    select jsonb_build_object('employees',coalesce((
      select jsonb_agg(jsonb_build_object('id',e.id,'employee_code',e.employee_code,'full_name',e.full_name,'hire_date',e.hire_date,'termination_date',e.termination_date,
        'position',r.position,'department',r.department,'probation_end',r.probation_end,'contract_end',r.contract_end) order by e.employee_code,e.id)
      from public.hr_ssf_employees e left join public.hr_employee_records r on r.org_id=e.org_id and r.employee_id=e.id
      where e.org_id=p_org
    ),'[]'::jsonb),'documents',coalesce((
      select jsonb_agg(jsonb_build_object('id',d.id,'employee_id',d.employee_id,'created_at',d.created_at) order by d.created_at,d.id)
      from public.hr_employee_documents d where d.org_id=p_org
    ),'[]'::jsonb)) into result;
    insert into public.audit_log(org_id,actor_id,entity,action,summary)
      values(p_org,auth.uid(),'hr_employee','read','Read HR employee view');
    return result;
  elsif p_command='document' then
    select * into document from public.hr_employee_documents where org_id=p_org and id=(p_data->>'id')::uuid;
    if not found then raise exception 'Document unavailable' using errcode='P0002'; end if;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org,auth.uid(),'hr_employee_document',document.id,'read','Read encrypted employee document');
    return jsonb_build_object('id',document.id,'employee_id',document.employee_id,'metadata',document.metadata,'ciphertext',document.ciphertext);
  elsif p_command not in ('save','attach','check_employee') or p_command is null then
    raise exception 'Invalid HR command' using errcode='22023';
  end if;
  employee:=(p_data->>'employee_id')::uuid;
  select hire_date into hired from public.hr_ssf_employees where org_id=p_org and id=employee for update;
  if not found then raise exception 'Employee unavailable' using errcode='P0002'; end if;
  if not private.hr_ssf_manager(p_org) then raise exception 'HR administrator access required' using errcode='42501'; end if;
  if p_command='check_employee' then return '{}'::jsonb; end if;
  if p_command='save' then
    probation:=nullif(p_data->>'probation_end','')::date;
    ending:=nullif(p_data->>'contract_end','')::date;
    if probation<hired or ending<hired then raise exception 'Contract dates cannot precede hire date' using errcode='22023'; end if;
    insert into public.hr_employee_records(org_id,employee_id,position,department,probation_end,contract_end)
      values(p_org,employee,btrim(p_data->>'position'),btrim(p_data->>'department'),probation,ending)
      on conflict(org_id,employee_id) do update set position=excluded.position,department=excluded.department,
        probation_end=excluded.probation_end,contract_end=excluded.contract_end,updated_at=now();
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org,auth.uid(),'hr_employee',employee,'updated','Updated HR employee record');
  else
    insert into public.hr_employee_documents(org_id,id,employee_id,metadata,ciphertext)
      values(p_org,(p_data->>'id')::uuid,employee,p_data->>'metadata',p_data->>'ciphertext');
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org,auth.uid(),'hr_employee_document',(p_data->>'id')::uuid,'attached','Attached encrypted employee document');
  end if;
  return '{}'::jsonb;
end;
$$;
revoke all on function public.hr_employee_command(uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.hr_employee_command(uuid,text,jsonb) to authenticated;

create function private.guard_employee_contract_dates()
returns trigger language plpgsql set search_path='' as $$
begin
  if exists(select 1 from public.hr_employee_records where org_id=new.org_id and employee_id=new.id and (probation_end<new.hire_date or contract_end<new.hire_date)) then
    raise exception 'Hire date cannot follow contract dates' using errcode='22023';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_employee_contract_dates() from public,anon,authenticated,service_role;
create trigger guard_employee_contract_dates before update of hire_date on public.hr_ssf_employees
  for each row execute function private.guard_employee_contract_dates();

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,case when a.attname in ('metadata','ciphertext') then 'sensitive' else 'personal' end,
  case when a.attname in ('metadata','ciphertext') then 'application_encrypted' else 'unverified' end,true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relname in ('hr_employee_records','hr_employee_documents') and c.relkind='r'
on conflict do nothing;
