begin;
alter table public.roles disable trigger guard_role_catalog;
update public.roles set name_en='IT Operations',name_th='ฝ่ายปฏิบัติการ IT' where key='technology_ops';
alter table public.roles enable trigger guard_role_catalog;

-- Authority is separate from job roles, role names and the IT policy.
create table private.ai_team_members(
 org_id uuid, user_id uuid, primary key(org_id,user_id),
 foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade
);
alter table private.ai_team_members enable row level security;
alter table private.ai_team_members force row level security;
revoke all on private.ai_team_members from public,anon,authenticated,service_role,ai_action_worker;

alter table public.org_custom_roles add column ai_approved boolean not null default false;
alter table public.org_user_custom_roles add column ai_assigned boolean not null default false;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
 values('org_custom_roles','ai_approved','internal','unverified',true),
 ('org_user_custom_roles','ai_assigned','internal','unverified',true);

-- Keep account operations and bot drafting. IT alone cannot delegate custom roles or ACLs.
create or replace function private.custom_role_it_orgs() returns uuid[] language sql stable set search_path='' as $$
 select '{}'::uuid[]
$$;
create policy assignment_insert on public.ai_bot_acl as restrictive for insert to authenticated
 with check(org_id=any((select private.governance_orgs('{owner,admin}'))::uuid[]));
create policy assignment_update on public.ai_bot_acl as restrictive for update to authenticated
 using(org_id=any((select private.governance_orgs('{owner,admin}'))::uuid[]));
create policy assignment_delete on public.ai_bot_acl as restrictive for delete to authenticated
 using(org_id=any((select private.governance_orgs('{owner,admin}'))::uuid[]));
do $$
declare cmd text:=pg_get_functiondef('public.manage_org_member(uuid,uuid,jsonb,text,text,timestamptz)'::regprocedure);
 marker text:='(cardinality(bots)>0 and can_bot is false)';
begin
 if position(marker in cmd)=0 then raise exception 'account command changed'; end if;
 execute replace(cmd,marker,'cardinality(bots)>0 or jsonb_array_length(coalesce(nullif(c->''custom_role_ids'',''null''),''[]''))>0');
end $$;

create function private.ai_candidate(o uuid,u uuid) returns boolean language sql stable set search_path='' as $$
 select private.governance_role(o,u)='member' and private.custom_role_member(o,u)
 and not exists(select from public.user_roles where org_id=o and user_id=u and role_key='internal_audit')
$$;
create function private.ai_authority(o uuid) returns text language sql stable set search_path='' as $$
 select case when private.governance_role(o,auth.uid())='owner' then 'owner'
   when private.ai_candidate(o,auth.uid()) and exists(select from private.ai_team_members where org_id=o and user_id=auth.uid()) then 'ai_team' end
 where o=any(private.member_org_ids()) and private.session_assurance_allowed()
 and not (o=any(private.sso_blocked_org_ids()))
 and not exists(select from public.user_roles where org_id=o and user_id=auth.uid() and role_key='internal_audit')
$$;
create function private.ai_profile(r public.org_custom_roles) returns boolean language sql stable set search_path='' as $$
 select r.category='bot_only' and r.allowed_tabs='[]' and r.base_preset='member'
 and jsonb_array_length(r.assigned_bot_ids)>0 and not exists(
  select from jsonb_array_elements_text(r.assigned_bot_ids) x(id)
  where not exists(select from public.ai_bots b where b.org_id=r.org_id and b.id::text=x.id and b.visibility<>'private' and b.archived_at is null))
$$;
revoke all on function private.ai_candidate(uuid,uuid),private.ai_authority(uuid),private.ai_profile(public.org_custom_roles) from public,anon,authenticated,service_role;

-- An IT editor cannot repurpose an approved or assigned specialist.
create function private.guard_ai_profile_bot() returns trigger language plpgsql security definer set search_path='' as $$
begin
 if private.governance_role(old.org_id,auth.uid())='technology_ops'
 and (exists(select from public.org_custom_roles r where r.org_id=old.org_id and r.assigned_bot_ids ? old.id::text)
   or exists(select from public.ai_bot_acl a where a.org_id=old.org_id and a.bot_id=old.id))
 then raise insufficient_privilege; end if;
 if tg_op='DELETE' then return old; end if;
 return new;
end $$;
revoke all on function private.guard_ai_profile_bot() from public,anon,authenticated,service_role;
create trigger protect_assigned_bot before update or delete on public.ai_bots for each row execute function private.guard_ai_profile_bot();

-- Assignment DML remains owner-only via RLS. Only the checked command runs as definer.
create or replace function private.require_custom_role_writer() returns trigger language plpgsql security definer set search_path='' as $$
begin
 if current_setting('role',true)='authenticated' and cardinality(private.governance_orgs('{owner}'))=0
 and not (tg_table_name='org_user_custom_roles' and exists(select from private.ai_team_members where user_id=auth.uid() and private.ai_authority(org_id)='ai_team'))
 then raise insufficient_privilege; end if;
 return null;
end $$;

create function private.guard_ai_assignment() returns trigger language plpgsql security definer set search_path='' as $$
declare
 o uuid:=coalesce(new.org_id,old.org_id); u uuid:=coalesce(new.user_id,old.user_id);
 rid uuid:=coalesce(new.custom_role_id,old.custom_role_id);
 actor uuid:=auth.uid(); ar text; op text;
begin
 if actor is null and tg_op='INSERT' and current_setting('role',true) is distinct from 'authenticated' then
  actor:=new.assigned_by;
  if private.governance_role(o,actor)='owner' then ar:='owner'; end if;
 else ar:=private.ai_authority(o); end if;
 if ar is null or (ar='ai_team' and (not coalesce(new.ai_assigned,old.ai_assigned) or u=actor)) then raise insufficient_privilege; end if;
 if tg_op='INSERT' then new.assigned_by:=actor; end if;
 op:=case tg_op when 'INSERT' then 'custom_role.assign' else 'custom_role.remove' end;
 insert into public.it_governance_audit(org_id,actor_user_id,actor_role,action,target_type,target_id,summary)
 values(o,actor,ar,op,'custom_role',rid::text,concat_ws(' ',op,u));
 if tg_op='DELETE' then return old; end if;
 return new;
end $$;
revoke all on function private.guard_ai_assignment() from public,anon,authenticated,service_role;
drop trigger guard_custom_assignment on public.org_user_custom_roles;
create trigger guard_custom_assignment before insert or delete on public.org_user_custom_roles for each row execute function private.guard_ai_assignment();

create function public.ai_team(p_org_id uuid) returns jsonb language plpgsql stable security definer set search_path='' as $$
declare ar text:=private.ai_authority(p_org_id);
begin
 if ar is null then return '{}'::jsonb; end if;
 return jsonb_build_object('owner',ar='owner',
 'members',array(select jsonb_build_object('id',m.user_id,'name',coalesce(nullif(p.full_name,''),m.user_id::text),
   'team',ar='owner' and t.user_id is not null,'eligible',private.ai_candidate(p_org_id,m.user_id),
   'baseline',a.baseline,'assigned',a.assigned,'fixed',a.fixed)
  from public.memberships m left join public.profiles p on p.id=m.user_id
  left join private.ai_team_members t using(org_id,user_id)
  cross join lateral (select coalesce(bool_or(not ai_assigned),false) baseline,
   coalesce(jsonb_agg(custom_role_id) filter(where not ai_assigned and (ar='owner' or exists(select from public.org_custom_roles x where x.id=custom_role_id and x.ai_approved))),'[]') fixed,
   coalesce(jsonb_agg(custom_role_id) filter(where ai_assigned),'[]') assigned
   from public.org_user_custom_roles where org_id=m.org_id and user_id=m.user_id) a
  where m.org_id=p_org_id and m.user_id<>auth.uid() and
    ((ar='owner' and t.user_id is not null) or (private.ai_candidate(p_org_id,m.user_id) and (ar='owner' or a.baseline)))
  order by p.full_name,m.user_id),
 'profiles',array(select jsonb_build_object('id',r.id,'name_th',r.name_th,'name_en',r.name_en,'approved',r.ai_approved,
  'tools',r.allowed_tools,'bots',array(select b.name from public.ai_bots b where b.org_id=p_org_id and r.assigned_bot_ids ? b.id::text and b.visibility<>'private' order by b.name))
  from public.org_custom_roles r where r.org_id=p_org_id and (r.ai_approved or ar='owner') and private.ai_profile(r) order by r.slug));
end $$;

create function public.set_ai_team(p_org_id uuid,p_action text,p_target uuid,p_profile uuid,p_enabled boolean)
returns void language plpgsql security definer set search_path='' as $$
declare ar text; actor uuid:=auth.uid();
begin
 if p_enabled is null or p_target is null then raise invalid_parameter_value; end if;
 perform 1 from private.ai_team_members where org_id=p_org_id and user_id=actor for share;
 ar:=private.ai_authority(p_org_id);
 if ar is null then raise insufficient_privilege; end if;
 if p_action='team' and ar='owner' then
   if p_enabled then
    if private.ai_candidate(p_org_id,p_target) is not true then raise insufficient_privilege; end if;
    insert into private.ai_team_members values(p_org_id,p_target);
   else
    delete from private.ai_team_members where org_id=p_org_id and user_id=p_target;
    if not found then raise insufficient_privilege; end if;
   end if;
 elsif p_action='profile' and ar='owner' then
   update public.org_custom_roles r set ai_approved=p_enabled
    where r.org_id=p_org_id and r.id=p_target and (not p_enabled or private.ai_profile(r));
   if not found then raise insufficient_privilege; end if;
 elsif p_action='assign' and p_target<>actor then
   perform 1 from public.memberships where org_id=p_org_id and user_id=p_target for update;
   if private.ai_candidate(p_org_id,p_target) is not true then raise insufficient_privilege; end if;
   perform 1 from public.org_user_custom_roles where org_id=p_org_id and user_id=p_target and not ai_assigned for share;
   if not found then raise insufficient_privilege; end if;
   if p_enabled then
    if (select count(*) from public.org_user_custom_roles where org_id=p_org_id and user_id=p_target)>=200 then raise insufficient_privilege; end if;
    perform 1 from public.org_custom_roles r where r.org_id=p_org_id and r.id=p_profile and r.ai_approved and private.ai_profile(r) for share;
    if not found then raise insufficient_privilege; end if;
    insert into public.org_user_custom_roles(org_id,user_id,custom_role_id,ai_assigned) values(p_org_id,p_target,p_profile,true);
   else
    delete from public.org_user_custom_roles where org_id=p_org_id and user_id=p_target and custom_role_id=p_profile and ai_assigned;
    if not found then raise insufficient_privilege; end if;
   end if;
   return;
 else raise insufficient_privilege; end if;
 insert into public.it_governance_audit(org_id,actor_user_id,actor_role,action,target_type,target_id,summary)
 values(p_org_id,actor,ar,'ai.'||p_action,p_action,p_target::text,case when p_enabled then 'grant' else 'revoke' end);
end $$;
revoke all on function public.ai_team(uuid),public.set_ai_team(uuid,text,uuid,uuid,boolean) from public,anon,service_role;
grant execute on function public.ai_team(uuid),public.set_ai_team(uuid,text,uuid,uuid,boolean) to authenticated;
commit;
