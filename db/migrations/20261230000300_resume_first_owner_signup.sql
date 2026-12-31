-- Earlier native signups could reserve the first account before MFA blocked
-- workspace creation. The submitted workspace name was never saved.
update auth.users u
set raw_app_meta_data = coalesce(u.raw_app_meta_data, '{}'::jsonb)
                        || jsonb_build_object('obserp_pending_workspace', 'Workspace')
from private.installation_bootstrap b
where b.singleton and b.first_signup_user_id = u.id and u.deleted_at is null
  and not (coalesce(u.raw_app_meta_data, '{}'::jsonb) ? 'obserp_pending_workspace')
  and not exists (select from public.workspace_requests where user_id = u.id)
  and not exists (select from public.organizations);

-- obserpd reads the same installation decision as the pre-create hook.
do $$ begin
  if exists (select from pg_roles where rolname = 'boombignose_auth') then
    grant execute on function public.installation_signup_open() to boombignose_auth;
  end if;
end $$;
