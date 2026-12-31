-- Main gained privacy request settings and a local-drive server queue while #352
-- was under review. Preserve their staff-only/server-only contracts explicitly.
insert into private.guardrail_table_rules values
 ('public','dsr_settings','shared','{}','{}','Owner/admin privacy request settings; existing staff RLS remains authoritative'),
 ('public','dsr_requests','shared','{}','{}','Owner/admin privacy request records; existing staff RLS remains authoritative'),
 ('public','dsr_events','shared','{}','{}','Owner/admin privacy request history; existing staff RLS remains authoritative'),
 ('public','drive_purged_objects','server_only','{}','{}','Local-drive byte cleanup queue; explicit server-only RLS remains authoritative');
do $$
declare target text;
begin
 foreach target in array array['dsr_settings','dsr_requests','dsr_events','drive_purged_objects'] loop
  execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))',target);
 end loop;
end;
$$;
