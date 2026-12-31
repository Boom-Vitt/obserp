-- Historical workspace records have no site attribution. Do not invent one.
alter table public.video_meetings add column room_name text not null default '' check (length(room_name)<=120);
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('video_meetings','room_name','personal','unverified',true),
  ('video_meetings','site_code','internal','metadata',false),
  ('knowledge_notes','site_code','internal','metadata',false),
  ('drive_files','site_code','internal','metadata',false);

-- An operating view narrows, never replaces, the grant on the record itself.
create function private.workspace_site_visible(o uuid, s text, m text)
returns boolean language sql stable security definer set search_path='' as $$
  select s is null or (
    s=coalesce(private.memory_site(o),s) and exists(
      select from public.user_roles u
      join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
      join public.role_permissions a on a.role_key=u.role_key and a.permission_key=m||':access'
      left join public.staff_role_bindings b on (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key)
      where u.org_id=o and u.user_id=auth.uid()
        and ((b.active and s=any(b.site_codes)) or (b.role_key is null and u.role_key in ('owner','admin','grp_cfo')))
    )
  )
$$;
revoke all on function private.workspace_site_visible(uuid,text,text) from public,anon,service_role;
grant execute on function private.workspace_site_visible(uuid,text,text) to authenticated;

do $$
declare t text; m text;
begin
  for t,m in values ('drive_files','drive'),('video_meetings','meetings'),('knowledge_notes','notes') loop
    execute format('alter table public.%I add column site_code text, add foreign key(org_id,site_code) references public.org_sites(org_id,site_code)',t);
    execute format('create index %I on public.%I(org_id,site_code)',t||'_workspace_site',t);
    execute format('create trigger bind_workspace_site before insert or update of site_code on public.%I for each row execute function private.bind_workspace_site()',t);
    execute format('create policy workspace_site on public.%I as restrictive for all to authenticated using (private.workspace_site_visible(org_id,site_code,%L))',t,m);
  end loop;
end $$;

-- Keep the existing service-only upload RPC, quota, versioning and audit.
-- Only the native backend session can call this adapter. Its actor comes from
-- the same verified transaction as other writes, never from a submitted ID.
create function public.workspace_drive_commit(p_org uuid,p_name text,p_version uuid,p_size bigint,p_type text,p_sha256 text)
returns uuid language plpgsql security definer set search_path='' as $$
declare u uuid:=auth.uid(); sid uuid:=(current_setting('request.jwt.claims',true)::jsonb->>'session_id')::uuid;
begin
  if session_user <> 'boombignose_rest' or u is null or sid is null or
    (current_setting('request.jwt.claims',true)::jsonb->>'aal') is distinct from 'aal2'
    or not private.is_org_member(p_org) then raise insufficient_privilege; end if;
  perform private.require_module_action(p_org,'drive','create');
  return public.drive_record_upload(p_org,u,null,null,p_name,p_version,p_size,p_type,p_sha256,sid);
end $$;
revoke all on function public.workspace_drive_commit(uuid,text,uuid,bigint,text,text) from public,anon,service_role;
grant execute on function public.workspace_drive_commit(uuid,text,uuid,bigint,text,text) to authenticated;
