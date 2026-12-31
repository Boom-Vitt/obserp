-- TURN passwords stay in video_meeting_turn_secrets, which authenticated
-- roles cannot read directly. get_video_meeting_ice_config used to return
-- that password to every workspace member when the meeting id was omitted,
-- which bypassed the admission check used by the meeting room.
--
-- Reveal the password only to an admitted participant of that meeting, or to
-- workspace staff running a connectivity check with no meeting id. Other
-- members still learn whether a credential is configured.

create or replace function public.get_video_meeting_ice_config(
  p_org uuid,
  p_meeting uuid default null
)
returns jsonb
language plpgsql
stable
security definer
set search_path = ''
as $$
declare
  s public.video_meeting_settings;
  cred text;
  reveal boolean := false;
begin
  if not private.is_org_member(p_org) then
    raise exception 'Not permitted' using errcode = '42501';
  end if;

  if p_meeting is null then
    reveal := private.is_org_staff(p_org);
  elsif private.is_meeting_admitted(p_org, p_meeting) then
    reveal := true;
  else
    raise exception 'Meeting admission required' using errcode = '42501';
  end if;

  select * into s from public.video_meeting_settings where org_id = p_org;
  select turn_credential into cred from public.video_meeting_turn_secrets where org_id = p_org;

  return jsonb_build_object(
    'stun_urls', coalesce(to_jsonb(s.stun_urls), '[]'::jsonb),
    'turn_urls', coalesce(to_jsonb(s.turn_urls), '[]'::jsonb),
    'turn_username', coalesce(s.turn_username, ''),
    'turn_credential', case when reveal then coalesce(cred, '') else '' end,
    'has_turn_credential', (cred is not null and length(cred) > 0),
    'sfu_url', coalesce(s.sfu_url, ''),
    'mesh_max_peers', coalesce(s.mesh_max_peers, 6)
  );
end;
$$;

revoke all on function public.get_video_meeting_ice_config(uuid, uuid) from public, anon, service_role;
grant execute on function public.get_video_meeting_ice_config(uuid, uuid) to authenticated;
