create table public.payroll_tax_profiles (
  org_id uuid not null references public.organizations(id) on delete cascade,
  employee_id uuid not null,
  tax_year integer not null check(tax_year between 2000 and 9998),
  progressive boolean not null default false,
  tax_id text not null default '' check(tax_id ~ '^([0-9]{13})?$'),
  additional_allowances_satang bigint not null default 0 check(additional_allowances_satang between 0 and 99999999900),
  primary key(org_id,employee_id,tax_year),
  foreign key(org_id,employee_id) references public.memberships(org_id,user_id)
);
alter table public.payroll_tax_profiles enable row level security;
alter table public.payroll_tax_profiles force row level security;
revoke all on public.payroll_tax_profiles from anon,authenticated,service_role;
grant select on public.payroll_tax_profiles to authenticated;
create policy payroll_tax_profiles_read on public.payroll_tax_profiles for select to authenticated using(private.payroll_access(org_id));

create function public.payroll_set_tax_profile(p_org_id uuid,p_employee_id uuid,p_tax_year integer,p_progressive boolean,p_tax_id text,p_additional_allowances_satang bigint)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.payroll_access(p_org_id) then raise exception 'Payroll access required'; end if;
  insert into public.payroll_tax_profiles(org_id,employee_id,tax_year,progressive,tax_id,additional_allowances_satang)
    values(p_org_id,p_employee_id,p_tax_year,p_progressive,p_tax_id,p_additional_allowances_satang)
    on conflict(org_id,employee_id,tax_year) do update set progressive=excluded.progressive,tax_id=excluded.tax_id,additional_allowances_satang=excluded.additional_allowances_satang;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'payroll_tax_profile',p_employee_id,'updated','Updated an annual employee tax declaration');
end;
$$;
revoke all on function public.payroll_set_tax_profile(uuid,uuid,integer,boolean,text,bigint) from public,anon,authenticated,service_role;
grant execute on function public.payroll_set_tax_profile(uuid,uuid,integer,boolean,text,bigint) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'payroll_tax_profiles',a.attname,'personal','unverified',true
from pg_catalog.pg_attribute a where a.attrelid='public.payroll_tax_profiles'::regclass and a.attnum>0 and not a.attisdropped
on conflict do nothing;
