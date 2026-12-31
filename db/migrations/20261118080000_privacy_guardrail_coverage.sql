-- Main added a command-only processing-record history and a shared logging
-- setting while #352 was under review. Preserve their established authority.
insert into private.guardrail_table_rules values
 ('public','ropa_versions','server_only','{}','{}','Processing-record versions are read and written only by the owner/admin command');
create policy guardrail_session on public.ropa_versions as restrictive for all to authenticated
 using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
-- Scope changes remain command-only so they always append their audit event.
grant select(data_access_log_scope) on public.org_settings to authenticated;
