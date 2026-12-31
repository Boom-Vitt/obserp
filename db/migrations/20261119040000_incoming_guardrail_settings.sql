-- Retention settings retain the existing staff-only read and audited commands.
insert into private.guardrail_table_rules values
 ('public','personal_data_retention','shared','{}','{}','Owner/admin personal-data retention settings; existing staff RLS and commands remain authoritative');
create policy guardrail_session on public.personal_data_retention as restrictive for all to authenticated
 using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));

-- These recipient fields were added after the shared metadata column allowlist.
revoke select(pos_promptpay_kind,pos_promptpay_proxy,pos_promptpay_name) on public.org_settings from public,anon,authenticated;
create function public.read_pos_payment_settings(p_org_id uuid)
returns table(pos_promptpay_kind text,pos_promptpay_proxy text,pos_promptpay_name text)
language plpgsql stable security definer set search_path='' as $$
begin
 perform private.assert_pos_access(p_org_id);
 return query select s.pos_promptpay_kind,s.pos_promptpay_proxy,s.pos_promptpay_name
   from public.org_settings s where s.org_id=p_org_id;
end;
$$;
revoke all on function public.read_pos_payment_settings(uuid) from public,anon,service_role;
grant execute on function public.read_pos_payment_settings(uuid) to authenticated;
notify pgrst,'reload schema';
