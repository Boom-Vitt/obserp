-- Technology Operations is an assignable job role with a member base. Module access comes
-- from the member's other assignments. Existing memberships are untouched.
insert into public.roles (key, name_en, name_th, base_role, position)
select 'technology_ops', 'Technology Operations', 'ฝ่ายเทคโนโลยี', 'member', coalesce(max(position), 0) + 1
from public.roles
on conflict (key) do nothing;

create or replace function public.workspace_acl(p_org_id uuid)
returns jsonb language plpgsql stable security invoker set search_path = '' as $$
begin
  if not private.is_org_staff(p_org_id) then
    raise insufficient_privilege using message = 'Workspace administrator required';
  end if;

  return jsonb_build_object(
    'roles', (
      select jsonb_agg(jsonb_build_object('key', r.key, 'en', r.name_en, 'th', r.name_th)
        order by case r.key when 'owner' then 0 when 'admin' then 1 when 'technology_ops' then 2 else 3 end, r.position)
      from public.roles r where r.org_id is null or r.org_id = p_org_id
    ),
    'members', (
      select coalesce(jsonb_agg(jsonb_build_object(
        'id', m.user_id, 'name', p.full_name, 'base_role', m.role,
        'active', m.deactivated_at is null, 'roles', array(
          select ur.role_key from public.user_roles ur
          where ur.org_id = m.org_id and ur.user_id = m.user_id order by ur.role_key
        )
      ) order by case m.role when 'owner' then 0 when 'admin' then 1 else 2 end,
        p.full_name, m.user_id), '[]'::jsonb)
      from public.memberships m left join public.profiles p on p.id = m.user_id
      where m.org_id = p_org_id
    )
  );
end;
$$;

revoke all on function public.workspace_acl(uuid) from public, anon, service_role;
grant execute on function public.workspace_acl(uuid) to authenticated;
