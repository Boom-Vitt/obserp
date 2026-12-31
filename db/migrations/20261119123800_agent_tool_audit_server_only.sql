-- AI Agent tool-call audit trail, second part (issue #338).
--
-- 1. Tool-call rows are written by the app server only. The server writes them
--    with the service role after it has verified the caller, so a signed-in
--    session can no longer append a made-up `agent_tool` row through the API.
-- 2. Tool-call rows get a retention period, set per workspace with the existing
--    personal-data retention settings and applied by the same manual run and
--    scheduled job. No period is set by default, so rows are kept until an
--    owner or admin chooses one. The shortest period is 90 days.

create policy agent_tool_audit_trusted on public.audit_log as restrictive for insert to authenticated
  with check (entity <> 'agent_tool');

alter table public.personal_data_retention
  drop constraint personal_data_retention_category_check,
  add constraint personal_data_retention_category_check
    check(category in ('leads','lead_submissions','contacts','channel_messages','agent_tool_calls'));

-- Removes tool-call rows older than the workspace's period. A dry run counts the
-- same rows and removes nothing. The purge itself is recorded with a count only.
create function private.apply_agent_tool_retention(p_org uuid, p_dry_run boolean, p_limit integer) returns integer
language plpgsql set search_path='' as $$
declare cutoff timestamptz:=private.personal_data_cutoff(p_org,'agent_tool_calls'); ids uuid[];
begin
  if cutoff is null then return 0; end if;
  select coalesce(array_agg(due.id),'{}'::uuid[]) into ids from (
    select id from public.audit_log
    where org_id=p_org and entity='agent_tool' and created_at<cutoff
    order by created_at limit p_limit) due;
  if not p_dry_run and cardinality(ids)>0 then
    delete from public.audit_log where org_id=p_org and entity='agent_tool' and id=any(ids);
    perform private.personal_data_audit(p_org,'agent_tool_calls_purged',null,jsonb_build_object('agent_tool_calls',cardinality(ids)));
  end if;
  return cardinality(ids);
end;
$$;
revoke all on function private.apply_agent_tool_retention(uuid,boolean,integer) from public, anon, authenticated, service_role;

-- Same body as 20261115134500 plus the tool-call category and its 90-day floor.
create or replace function public.set_personal_data_retention(p_org uuid, p_category text, p_days integer) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data settings denied' using errcode='42501'; end if;
  if p_category is null or p_category not in ('leads','lead_submissions','contacts','channel_messages','agent_tool_calls')
    or (p_days is not null and p_days not between 1 and 36500)
    or (p_category='agent_tool_calls' and p_days<90) then
    raise exception 'Invalid retention setting' using errcode='22023';
  end if;
  if p_days is null then
    delete from public.personal_data_retention where org_id=p_org and category=p_category;
  else
    insert into public.personal_data_retention(org_id,category,retain_days,updated_by) values(p_org,p_category,p_days,auth.uid())
      on conflict(org_id,category) do update set retain_days=excluded.retain_days, updated_by=excluded.updated_by, updated_at=now();
  end if;
  perform private.personal_data_audit(p_org,'retention_updated',null,jsonb_build_object('category',p_category,'days',p_days));
end;
$$;

create or replace function public.run_personal_data_retention(p_org uuid, p_dry_run boolean default true) returns jsonb
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data retention denied' using errcode='42501'; end if;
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
    pass:=private.apply_personal_data_retention(workspace,coalesce(p_dry_run,false),p_limit)
      || jsonb_build_object('agent_tool_calls',private.apply_agent_tool_retention(workspace,coalesce(p_dry_run,false),p_limit));
    foreach category in array array['leads','lead_submissions','contacts','channel_messages','agent_tool_calls'] loop
      total:=jsonb_set(total,array[category],to_jsonb((total->>category)::integer+(pass->>category)::integer));
    end loop;
  end loop;
  return total||jsonb_build_object('dryRun',coalesce(p_dry_run,false));
end;
$$;
