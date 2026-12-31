-- Preserve all shared retention categories while locking before contact erasure.
create or replace function public.run_personal_data_retention(p_org uuid, p_dry_run boolean default true) returns jsonb
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data retention denied' using errcode='42501'; end if;
  if not coalesce(p_dry_run,true) then
    perform 1 from public.organizations where id=p_org for update;
  end if;
  return private.apply_personal_data_retention(p_org,coalesce(p_dry_run,true),500)
    || jsonb_build_object('agent_tool_calls',private.apply_agent_tool_retention(p_org,coalesce(p_dry_run,true),500));
end;
$$;

create or replace function public.purge_personal_data(p_limit integer default 200, p_dry_run boolean default false) returns jsonb
language plpgsql security definer set search_path='' as $$
declare workspace uuid; pass jsonb; category text;
  total jsonb:='{"leads":0,"lead_submissions":0,"contacts":0,"channel_messages":0,"agent_tool_calls":0}'::jsonb;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Scheduled personal data access denied' using errcode='42501'; end if;
  if p_limit is null or p_limit not between 1 and 1000 then raise exception 'Invalid personal data batch' using errcode='22023'; end if;
  -- ponytail: every configured workspace in one call. Add a cursor if this ever times out.
  for workspace in select distinct org_id from public.personal_data_retention order by org_id loop
    if not coalesce(p_dry_run,false) then
      perform 1 from public.organizations where id=workspace for update;
    end if;
    pass:=private.apply_personal_data_retention(workspace,coalesce(p_dry_run,false),p_limit)
      || jsonb_build_object('agent_tool_calls',private.apply_agent_tool_retention(workspace,coalesce(p_dry_run,false),p_limit));
    foreach category in array array['leads','lead_submissions','contacts','channel_messages','agent_tool_calls'] loop
      total:=jsonb_set(total,array[category],to_jsonb((total->>category)::integer+(pass->>category)::integer));
    end loop;
  end loop;
  return total||jsonb_build_object('dryRun',coalesce(p_dry_run,false));
end;
$$;

revoke all on function public.run_personal_data_retention(uuid,boolean) from public,anon,service_role;
grant execute on function public.run_personal_data_retention(uuid,boolean) to authenticated;
revoke all on function public.purge_personal_data(integer,boolean) from public,anon,authenticated;
grant execute on function public.purge_personal_data(integer,boolean) to service_role;
