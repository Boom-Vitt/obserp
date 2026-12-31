-- Chat history and typing retain their existing channel/member boundaries.
insert into private.guardrail_table_rules values
 ('public','chat_message_history','module','{chat}','{chat}','Chat module plus existing channel membership and read-only grants'),
 ('public','chat_typing','module','{chat}','{chat}','Chat module plus existing channel membership and command-only writes');
do $$
declare target text;
begin
 foreach target in array array['chat_message_history','chat_typing'] loop
  execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))',target);
  execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using (private.has_any_module(org_id,%L::text[]))',target,'{chat}');
  execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check (private.has_any_module(org_id,%L::text[]))',target,'{chat}');
  execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using (private.has_any_module(org_id,%L::text[])) with check (private.has_any_module(org_id,%L::text[]))',target,'{chat}','{chat}');
  execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using (private.has_any_module(org_id,%L::text[]))',target,'{chat}');
 end loop;
end;
$$;
