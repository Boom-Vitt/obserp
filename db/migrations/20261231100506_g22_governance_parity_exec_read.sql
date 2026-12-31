-- #358. Retain the bot-access predicate on training and the run FK on results.
-- Their existing policies inherit admin rights through factory_orgs('train').
begin;
create function private.exec_read_orgs() returns setof uuid language sql stable security definer set search_path='' as $$
 select distinct r.org_id from public.user_roles r
 left join public.staff_role_bindings b using (org_id,user_id,role_key)
 where r.user_id=(select auth.uid()) and r.role_key in ('grp_exec','grp_cfo','site_exec')
   and coalesce(b.active,true) and r.org_id=any((select private.member_org_ids())::uuid[])
   and private.governance_role(r.org_id,r.user_id) is not null
   and not exists(select from public.user_roles a where a.org_id=r.org_id and a.user_id=r.user_id and a.role_key='internal_audit')
$$;
revoke all on function private.exec_read_orgs() from public,anon,service_role;
grant execute on function private.exec_read_orgs() to authenticated;

create or replace function private.factory_orgs(capability text) returns uuid[] language sql stable security definer set search_path='' as $$
 select private.governance_orgs('{owner}') || array(
  select p.org_id from public.workspace_it_policies p
  where p.org_id=any(private.governance_orgs('{admin,technology_ops}')) and case
   when capability='chat' then p.it_can_train_bots and p.it_can_view_staff_chats_redacted
   when p.org_id=any(private.governance_orgs('{admin}')) then true
   when capability='train' then p.it_can_train_bots
   when capability='publish' then p.it_can_train_bots and p.it_can_publish_bots_without_owner
   when capability='api' then p.it_can_manage_external_apis else false end)
$$;

create or replace function private.custom_role_it_orgs() returns uuid[] language sql stable security definer set search_path='' as $$
 select array(select org_id from public.workspace_it_policies
   where it_can_create_staff_accounts and org_id=any(private.governance_orgs('{technology_ops}')))
$$;

create or replace function private.guard_custom_role() returns trigger language plpgsql security definer set search_path='' as $$
declare
 actor uuid:=(select auth.uid()); o uuid:=coalesce(new.org_id,old.org_id);
 ar text; target uuid; role_id uuid; action_name text;
begin
 -- Only the native account command inserts assignments without an authenticated JWT.
 if tg_table_name='org_user_custom_roles' and tg_op='INSERT' and actor is null
    and current_setting('role',true) is distinct from 'authenticated' then actor:=new.assigned_by; end if;
 ar:=private.governance_role(o,actor);
 if ar is null or ar not in ('owner','technology_ops') then raise insufficient_privilege; end if;
 if ar='technology_ops' and not exists(select from public.workspace_it_policies where org_id=o and it_can_create_staff_accounts for share)
 then raise insufficient_privilege; end if;
 if tg_table_name='org_custom_roles' then
   role_id:=coalesce(new.id,old.id);
   if tg_op='UPDATE' and (old.org_id,old.id,old.created_by,old.created_at) is distinct from (new.org_id,new.id,new.created_by,new.created_at)
   then raise insufficient_privilege; end if;
   if ar='technology_ops' and exists(select from public.org_user_custom_roles a where a.org_id=o and a.custom_role_id=role_id
      and not private.custom_role_member(o,a.user_id)) then raise insufficient_privilege; end if;
   if tg_op='INSERT' then new.created_by:=actor; end if;
   if tg_op<>'DELETE' then
     new.updated_at:=now();
     if exists(select from jsonb_array_elements_text(new.assigned_bot_ids) x(id)
        where not exists(select from public.ai_bots b where b.org_id=o and b.id::text=x.id and b.visibility<>'private'))
     then raise invalid_parameter_value; end if;
   end if;
   action_name:='custom_role.'||case tg_op when 'INSERT' then 'create' when 'UPDATE' then 'update' else 'delete' end;
 else
   role_id:=coalesce(new.custom_role_id,old.custom_role_id);
   target:=coalesce(new.user_id,old.user_id);
   -- A cascade already checked the old role before its parent row disappeared.
   if ar='technology_ops' and (not private.custom_role_member(o,target)
     or (not (tg_op='DELETE' and pg_trigger_depth()>1) and not exists(
       select from public.org_custom_roles r where r.org_id=o and r.id=role_id
       and r.category='bot_only' and r.allowed_tabs='[]' and r.base_preset='member' for share)))
   then raise insufficient_privilege; end if;
   if tg_op='INSERT' then new.assigned_by:=actor; end if;
   action_name:=case tg_op when 'INSERT' then 'custom_role.assign' else 'custom_role.remove' end;
 end if;
 insert into public.it_governance_audit(org_id,actor_user_id,actor_role,action,target_type,target_id,summary)
 values(o,actor,ar,action_name,'custom_role',role_id::text,concat_ws(' ',action_name,target));
 if tg_op='DELETE' then return old; end if;
 return new;
end $$;

create or replace function private.account_member(o uuid,u uuid,actor uuid) returns jsonb language sql stable security definer set search_path='' as $$
 select jsonb_strip_nulls(jsonb_build_object('id',u,'name',coalesce(p.full_name,a.email,''),'email',coalesce(a.email,''),
  'base_role',m.role,
  'custom_role_ids',array(select custom_role_id from public.org_user_custom_roles where org_id=o and user_id=u order by custom_role_id),'active',m.deactivated_at is null and private.governance_login_active(a),
  'roles',array(select role_key from public.user_roles where org_id=o and user_id=u order by role_key),
  'branches',m.account_branches,'site_codes',array(
    select unnest(m.account_branches) union
    select unnest(sb.site_codes) from public.staff_role_bindings sb where sb.org_id=o and sb.user_id=u and sb.active),
  'bot_ids',array(
    select id from public.ai_bots where org_id=o and visibility='org' union
    select acl.bot_id from public.ai_bot_acl acl join public.ai_bots b on b.org_id=acl.org_id and b.id=acl.bot_id
    where acl.org_id=o and acl.subject_type='user' and acl.subject_id=u::text
      and (b.visibility<>'private' or b.owner_user_id=actor or private.governance_role(o,actor)='owner')),
  'must_change_password',coalesce(a.raw_app_meta_data->>'obserp_must_change_password'='true',false),
  'mfa_mode',case when public.account_guest_exempt(u) then 'exempt_demo_guest' else 'enroll_first_login' end,
  'last_sign_in_at',a.last_sign_in_at))
 from public.memberships m join auth.users a on a.id=m.user_id left join public.profiles p on p.id=m.user_id
 where m.org_id=o and m.user_id=u
$$;
create or replace function public.account_directory(o uuid,actor uuid) returns jsonb language plpgsql stable security definer set search_path='' as $$
declare ar text:=private.governance_role(o,actor);
begin
 if ar is null or ar not in ('owner','admin','technology_ops') then raise insufficient_privilege; end if;
 return jsonb_build_object(
 'members',array(select private.account_member(o,m.user_id,actor) from public.memberships m where m.org_id=o order by m.created_at,m.user_id),
 'roles',array(select jsonb_build_object('key',r.key,'en',r.name_en,'th',r.name_th,'base_role',r.base_role)
   from public.roles r where r.org_id is null or r.org_id=o order by r.position),
 'branches',array(select jsonb_build_object('code',b.branch_code,'name',b.name) from public.org_branches b where b.org_id=o and b.active order by b.branch_code),
 'bots',array(select jsonb_build_object('id',b.id,'name',b.name,'visibility',b.visibility,'access_count',
  case when b.visibility='org' then (select count(*) from public.memberships m where m.org_id=o)
  else (select count(*) from public.ai_bot_acl acl where acl.org_id=o and acl.bot_id=b.id) end)
  from public.ai_bots b where b.org_id=o and (ar='owner' or b.visibility<>'private' or b.owner_user_id=actor)
  order by b.name,b.id));
end $$;

drop policy view_examples on public.data_factory_ingest_queue;
drop policy review_examples on public.data_factory_ingest_queue;
drop policy manage_connectors on public.data_factory_connectors;
do $$
declare visible constant text := $p$
 org_id=any((select private.governance_orgs('{owner}'))::uuid[]) or
 (not is_owner_private and org_id=any((select private.factory_orgs('train'))::uuid[])
 and (source_kind not in ('chat','correction') or org_id=any((select private.factory_orgs('chat'))::uuid[]))
 and (bot_id is null or bot_id=any((select private.ai_bot_access_ids('read'))::uuid[])))
$p$;
begin
 execute format('create policy view_examples on public.data_factory_ingest_queue for select to authenticated using(%s)',visible);
 execute format('create policy review_examples on public.data_factory_ingest_queue for update to authenticated using(%s) with check(%s)',visible,visible);
end $$;

create policy manage_connectors on public.data_factory_connectors for all to authenticated
 using(org_id=any((select private.factory_orgs('api'))::uuid[]) and (allowed_cidr_override is null or org_id=any((select private.governance_orgs('{owner,admin}'))::uuid[])))
 with check(org_id=any((select private.factory_orgs('api'))::uuid[]) and (allowed_cidr_override is null or org_id=any((select private.governance_orgs('{owner,admin}'))::uuid[])));
drop policy baseline_read on public.workflow_baselines;
create policy baseline_read on public.workflow_baselines for select to authenticated using(org_id=any((select private.governance_orgs('{owner,admin,technology_ops}'))::uuid[]));
drop policy baseline_change on public.workflow_baselines;
create policy baseline_change on public.workflow_baselines for update to authenticated using(org_id=any((select private.governance_orgs('{owner,admin,technology_ops}'))::uuid[]))
 with check(org_id=any((select private.governance_orgs('{owner,admin,technology_ops}'))::uuid[]) and updated_by=(select auth.uid()));
drop policy summary_read on public.ai_micro_feedback;
create policy summary_read on public.ai_micro_feedback for select to authenticated using(org_id=any((select private.governance_orgs('{owner,admin,technology_ops}'))::uuid[]));
drop policy survey_read on public.user_satisfaction_surveys;
create policy survey_read on public.user_satisfaction_surveys for select to authenticated using(org_id=any((select private.governance_orgs('{owner,admin,technology_ops}'))::uuid[]));
drop policy backlog on public.optimization_backlog_items;
create policy backlog on public.optimization_backlog_items for all to authenticated using(org_id=any((select private.governance_orgs('{owner,admin,technology_ops}'))::uuid[]))
 with check(org_id=any((select private.governance_orgs('{owner,admin,technology_ops}'))::uuid[]));
do $$
declare t text;
 scope constant text := $p$org_id=any((select private.factory_orgs('train'))::uuid[]) and bot_id=any((select private.ai_bot_access_ids('read'))::uuid[])$p$;
begin
 foreach t in array array['ai_bot_versions','ai_bot_eval_cases','ai_bot_benchmark_runs'] loop
  execute format('drop policy training on public.%I',t);
  execute format('create policy training on public.%I for all to authenticated using (%s) with check (%s)',t,scope,scope);
 end loop;
end $$;
drop policy benchmark_results on public.ai_bot_benchmark_results;
create policy benchmark_results on public.ai_bot_benchmark_results for all to authenticated
 using(run_id in (select id from public.ai_bot_benchmark_runs)) with check(run_id in (select id from public.ai_bot_benchmark_runs));

create policy exec_read on public.workflow_baselines for select to authenticated using (org_id in (select private.exec_read_orgs()));
create policy exec_read on public.ai_micro_feedback for select to authenticated using (org_id in (select private.exec_read_orgs()));
create policy exec_read on public.user_satisfaction_surveys for select to authenticated using (org_id in (select private.exec_read_orgs()));

-- Chat history is site-specific. Legacy unscoped memories remain available
-- subject to the existing owner, knowledge-document and bot ACL policies.
alter table public.agent_conversations add column site_code text not null default '';
alter table public.agent_memories add column site_codes text[] not null default '{}';
alter table public.ai_bot_memories add column site_codes text[] not null default '{}';
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
 values ('agent_conversations','site_code','internal','unverified',true),
        ('agent_memories','site_codes','internal','unverified',true),
        ('ai_bot_memories','site_codes','internal','unverified',true) on conflict do nothing;

insert into public.rls_table_registry(table_name)
 values ('agent_conversations'),('agent_memories'),('ai_bot_memories') on conflict do nothing;

-- Match erpcore.roleGrantsSQL and erpwire.selectSite. The catalogue helper only
-- considers explicit staff bindings, so it misses an unbound single-site owner.
create function private.memory_site(o uuid) returns text
language sql stable security definer set search_path='' as $$
 with eligible as (
  select distinct s.site_code from public.user_roles u
  join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
  left join public.staff_role_bindings b on (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key)
  join public.org_sites s on s.org_id=u.org_id and (s.site_code=any(b.site_codes)
    or (b.role_key is null and u.role_key in ('owner','admin','grp_cfo')))
  where u.org_id=o and u.user_id=(select auth.uid()) and b.active is not false and private.is_org_member(o)
 )
 select coalesce(max(site_code) filter(where site_code=public.operating_site_choice(o)),
                 case when count(*)=1 then min(site_code) end)
 from eligible
$$;
revoke all on function private.memory_site(uuid) from public,anon,service_role;
grant execute on function private.memory_site(uuid) to authenticated;

create function private.bind_memory_site() returns trigger language plpgsql security definer set search_path='' as $$
declare site text;
begin
 if tg_table_name='agent_memories' then
  select c.site_code into site from public.agent_conversations c
   where (c.org_id,c.user_id,c.id)=(new.org_id,new.user_id,new.source_conversation_id);
 elsif new.scope='user_private' then
  site:=private.memory_site(new.org_id);
 end if;
 if nullif(site,'') is not null then new.site_codes:=array[site]; end if;
 return new;
end $$;
revoke all on function private.bind_memory_site() from public,anon,authenticated,service_role;
create trigger bind_memory_site before insert on public.agent_memories for each row execute function private.bind_memory_site();
create trigger bind_memory_site before insert on public.ai_bot_memories for each row execute function private.bind_memory_site();
create policy memory_site on public.agent_memories as restrictive for all to authenticated
 using (cardinality(site_codes)=0 or private.memory_site(org_id)=any(site_codes));
create policy memory_site on public.ai_bot_memories as restrictive for all to authenticated
 using (cardinality(site_codes)=0 or private.memory_site(org_id)=any(site_codes));
commit;
