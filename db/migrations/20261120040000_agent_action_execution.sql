-- Execute supported agent actions inside the human decision transaction (#365).
create function private.execute_agent_project_task()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_profile public.agent_profiles;
  v_project uuid;
  v_task uuid;
begin
  if tg_op = 'INSERT' then
    if new.tool_name <> 'propose_ocr_draft' and new.payload ? 'confirmedRecord' then
      raise exception 'Agent proposals cannot supply an execution receipt' using errcode = '22023';
    end if;
    return new;
  end if;

  if old.kind <> 'action' or new.status <> 'approved' or old.tool_name = 'propose_ocr_draft' then
    return new;
  end if;
  if old.status <> 'pending' then
    raise exception 'Agent action has already been decided' using errcode = '22023';
  end if;
  if old.tool_name <> 'propose_agent_output'
     or jsonb_typeof(old.payload) <> 'object'
     or old.payload ->> 'action' is distinct from 'create_project_task'
     or (old.payload - array['action','projectId']) <> '{}'::jsonb
     or jsonb_typeof(old.payload -> 'projectId') is distinct from 'string'
     or old.payload ->> 'projectId' !~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' then
    raise exception 'This action has no supported execution handler' using errcode = '22023';
  end if;
  if not private.is_org_member(old.org_id)
     or not ('assistant:access' = any(public.my_permissions(old.org_id)))
     or not ('projects:access' = any(public.my_permissions(old.org_id))) then
    raise exception 'Assistant and projects access required to execute agent actions' using errcode = '42501';
  end if;
  if not exists (select 1 from public.memberships where org_id = old.org_id and user_id = old.user_id)
     or not exists (
       select 1 from public.user_roles ur
       join public.role_permissions rp on rp.role_key = ur.role_key
       where ur.org_id = old.org_id and ur.user_id = old.user_id and rp.permission_key = 'assistant:access'
     ) or not exists (
       select 1 from public.user_roles ur
       join public.role_permissions rp on rp.role_key = ur.role_key
       where ur.org_id = old.org_id and ur.user_id = old.user_id and rp.permission_key = 'projects:access'
     ) then
    raise exception 'Proposing member no longer has action permissions' using errcode = '42501';
  end if;
  select * into v_profile from public.agent_profiles
    where org_id = old.org_id and user_id = old.user_id for update;
  if not found or v_profile.autonomy_level not in ('write_with_approval','full_auto_within_budget')
     or not ('propose_agent_output' = any(v_profile.granted_tools)) then
    raise exception 'Current agent profile does not permit this action' using errcode = '42501';
  end if;
  if v_profile.autonomy_level = 'write_with_approval' and not private.is_org_staff(old.org_id) then
    raise exception 'Workspace owner or admin approval is required' using errcode = '42501';
  end if;

  v_project := (old.payload ->> 'projectId')::uuid;
  perform 1 from public.projects where id = v_project and org_id = old.org_id for key share;
  if not found then
    raise exception 'Project not found in this workspace' using errcode = '22023';
  end if;
  insert into public.project_tasks(org_id, project_id, title, status, done)
    values(old.org_id, v_project, old.title, 'todo', false) returning id into v_task;
  new.payload := old.payload || jsonb_build_object('confirmedRecord',
    jsonb_build_object('table', 'project_tasks', 'id', v_task, 'projectId', v_project));
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values(old.org_id, auth.uid(), 'project_task', v_task, 'agent_task_created',
      'Human-approved agent action created a project task', jsonb_build_object('approval_id', old.id));
  return new;
end;
$$;
revoke all on function private.execute_agent_project_task() from public, anon, authenticated, service_role;
create trigger execute_agent_project_task
  before insert or update of status on public.agent_approvals
  for each row execute function private.execute_agent_project_task();
