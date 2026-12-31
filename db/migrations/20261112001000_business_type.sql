-- Navigation profiles remain local preferences; business type is workspace data.
alter table public.org_settings add column business_type text not null default 'general'
  check (business_type in ('general','clinic','hospital','retail','services','manufacturing','other'));

create function public.business_type_controls(p_type text) returns text[]
language sql immutable set search_path='' as $$
  select array['consent','rights','retention','breach','security_audit','encrypted_backup','ropa']::text[]
    || case when p_type in ('clinic','hospital') then array['explicit_consent','field_encryption','masking','access_audit','strict_retention','break_glass']
            when p_type='retail' then array['field_encryption','masking'] else array[]::text[] end
    || case when p_type='hospital' then array['research_export','interop_review'] else array[]::text[] end;
$$;
revoke all on function public.business_type_controls(text) from public,anon,service_role;
grant execute on function public.business_type_controls(text) to authenticated;

create function public.set_business_type(p_org uuid,p_type text,p_previous text,p_acknowledge boolean default false)
returns void language plpgsql security definer set search_path='' as $$
declare previous_type text; removed text[];
begin
  if not private.is_org_staff(p_org) then raise exception 'Only an owner or admin can change business type' using errcode='42501'; end if;
  if p_type is null or p_type not in ('general','clinic','hospital','retail','services','manufacturing','other') then
    raise exception 'Invalid business type' using errcode='22023';
  end if;
  -- Lock the workspace even before its first settings row exists.
  perform 1 from public.organizations where id=p_org for update;
  select business_type into previous_type from public.org_settings where org_id=p_org for update;
  previous_type:=coalesce(previous_type,'general');
  if p_previous is distinct from previous_type then raise exception 'Business type changed; reload before saving' using errcode='40001'; end if;
  if previous_type=p_type then return; end if;
  select coalesce(array_agg(control),array[]::text[]) into removed
    from unnest(public.business_type_controls(previous_type)) control
    where not control=any(public.business_type_controls(p_type));
  if cardinality(removed)>0 and p_acknowledge is not true then
    raise exception 'Acknowledge that stronger preset controls will be switched off' using errcode='22023';
  end if;
  insert into public.org_settings(org_id,business_type) values(p_org,p_type)
    on conflict(org_id) do update set business_type=excluded.business_type;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org,auth.uid(),'business_type',p_org,'changed','Changed workspace business type',
      jsonb_build_object('previous',previous_type,'next',p_type,'removed_controls',removed,'downgrade_acknowledged',p_acknowledge));
end $$;
revoke all on function public.set_business_type(uuid,text,text,boolean) from public,anon,service_role;
grant execute on function public.set_business_type(uuid,text,text,boolean) to authenticated;

-- Mandatory audit events are issued by the command, never caller-supplied rows.
create policy business_type_audit_trusted on public.audit_log as restrictive for insert to authenticated
  with check (entity<>'business_type');
