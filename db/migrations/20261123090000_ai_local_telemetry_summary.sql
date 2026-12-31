-- Caller-scoped telemetry stays available on both ERP and harness surfaces.
create index if not exists ops_agent_runs_actor_recent on public.ops_agent_runs(org_id, actor_id, created_at desc);

-- This schema calls owner/admin membership "staff". Reuse its MFA, SSO and
-- active-membership checks for the admin predicate; expose no new RPC.
create or replace function private.is_org_admin(p_org_id uuid)
returns boolean language sql stable set search_path = ''
as $$ select private.is_org_staff(p_org_id); $$;
revoke all on function private.is_org_admin(uuid) from public, anon, authenticated, service_role;

create or replace function public.my_ai_runtime_summary(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path = ''
as $$
declare
  summary jsonb;
  workspace_totals jsonb := null;
begin
  if (select auth.uid()) is null or p_org_id is null or not private.is_org_member(p_org_id) or not ('assistant:access' = any(public.my_permissions(p_org_id))) then
    raise exception 'Agent access denied' using errcode = '42501';
  end if;

  select jsonb_build_object(
    'windowDays', 30,
    'myRuns', count(*)::integer,
    'myCompletedRuns', count(*) filter (where status = 'completed')::integer,
    'myFailedRuns', count(*) filter (where status = 'failed')::integer,
    'myMeteredRuns', count(*) filter (where metered_request_count > 0)::integer,
    'myInputTokens', coalesce(sum(input_tokens), 0)::bigint,
    'myOutputTokens', coalesce(sum(output_tokens), 0)::bigint,
    'myAvgDurationMs', coalesce(round(avg(duration_ms))::integer, 0),
    'lastRunAt', max(created_at)
  ) into summary
  from public.ops_agent_runs
  where org_id = p_org_id and actor_id = (select auth.uid())
    and created_at >= now() - interval '30 days';

  if private.is_org_admin(p_org_id) then
    select jsonb_build_object(
      'totalRuns', count(*)::integer,
      'completedRuns', count(*) filter (where status = 'completed')::integer,
      'failedRuns', count(*) filter (where status = 'failed')::integer,
      'inputTokens', coalesce(sum(input_tokens), 0)::bigint,
      'outputTokens', coalesce(sum(output_tokens), 0)::bigint
    ) into workspace_totals
    from public.ops_agent_runs
    where org_id = p_org_id and created_at >= now() - interval '30 days';
  end if;
  return summary || jsonb_build_object('workspaceTotals', workspace_totals);
end;
$$;

revoke all on function public.my_ai_runtime_summary(uuid) from public, anon, authenticated, service_role;
grant execute on function public.my_ai_runtime_summary(uuid) to authenticated;
