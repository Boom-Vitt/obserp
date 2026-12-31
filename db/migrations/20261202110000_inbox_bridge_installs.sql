-- KAN-149 bridge mode: this server's pairing with the hosted obserp-connect relay (BOOMBIGNOSE_CONNECT_URL) and its event cursor.
-- Human administrator applies and verifies this file. Worker-only; no user or API access.
create table public.inbox_bridge_installs (
  origin text primary key check(length(origin)<=300 and origin ~ '^https://[^/@?#[:space:]]+$'),
  ciphertext text not null check(length(ciphertext)<=4096),
  event_cursor bigint not null default 0 check(event_cursor>=0)
);
alter table public.inbox_bridge_installs enable row level security;
alter table public.inbox_bridge_installs force row level security;
revoke all on public.inbox_bridge_installs from public,anon,authenticated,service_role;
insert into private.guardrail_table_rules values
  ('public','inbox_bridge_installs','server_only','{}','{}','Encrypted obserp-connect bridge pairing and cursor; bbn_inbox_worker commands only');
create policy guardrail_session on public.inbox_bridge_installs as restrictive for all to authenticated
  using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('inbox_bridge_installs','origin','internal','metadata',false),
  ('inbox_bridge_installs','ciphertext','sensitive','application_encrypted',false),
  ('inbox_bridge_installs','event_cursor','internal','metadata',false);

create function public.inbox_bridge_install(p_origin text)
returns jsonb language sql stable security definer set search_path='' as $$
  select jsonb_build_object('ciphertext',ciphertext,'cursor',event_cursor) from public.inbox_bridge_installs where origin=p_origin
$$;

-- First pairing wins; a concurrent second pairing reads the stored install back.
create function public.inbox_bridge_save_install(p_origin text,p_ciphertext text)
returns text language plpgsql security definer set search_path='' as $$
begin
  insert into public.inbox_bridge_installs(origin,ciphertext) values(p_origin,p_ciphertext) on conflict(origin) do nothing;
  return (select ciphertext from public.inbox_bridge_installs where origin=p_origin);
end $$;

create function public.inbox_bridge_set_cursor(p_origin text,p_cursor bigint)
returns void language sql security definer set search_path='' as $$
  update public.inbox_bridge_installs set event_cursor=greatest(event_cursor,p_cursor) where origin=p_origin
$$;

revoke all on function public.inbox_bridge_install(text),public.inbox_bridge_save_install(text,text),public.inbox_bridge_set_cursor(text,bigint) from public,anon,authenticated,service_role;
grant execute on function public.inbox_bridge_install(text),public.inbox_bridge_save_install(text,text),public.inbox_bridge_set_cursor(text,bigint) to bbn_inbox_worker;
