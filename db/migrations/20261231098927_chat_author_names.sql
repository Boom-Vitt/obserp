-- /chat names who wrote each message. Staff read only their own membership row, so the people
-- directory (assistant_workspace_profiles, invoker rights) gives them no other name and every
-- other author read as "สมาชิก". A member may know who wrote in the rooms they belong to: this
-- returns the display name of each author in those rooms, and no other profile field. The people
-- directory itself stays with owners and admins.
-- shortcut: reads the authors of every message in the caller's rooms; pass the page's author ids
-- once a room holds hundreds of thousands of messages.
-- or replace: demo databases already ran this file as 20261231090000_chat_author_names.sql.
create or replace function public.chat_author_names(p_org_id uuid)
returns table(id uuid, full_name text)
language sql stable security definer set search_path='' as $$
  select p.id, p.full_name
  from public.profiles p
  where (select private.chat_read_allowed(p_org_id))
    and p.id in (
      select m.author_id from public.chat_messages m
      join public.chat_channel_members me on me.org_id = m.org_id and me.channel_id = m.channel_id
      where m.org_id = p_org_id and me.user_id = (select auth.uid()));
$$;
revoke all on function public.chat_author_names(uuid) from public, anon, service_role;
grant execute on function public.chat_author_names(uuid) to authenticated;
