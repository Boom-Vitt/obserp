-- KAN-149 shared Meta app: one fixed webhook URL fans out by Page / Instagram account id.
-- Human administrator applies and verifies this file. Worker-only; no user or API access.
create table public.inbox_meta_accounts (
  account_id text primary key check(account_id ~ '^[0-9]{1,64}$'),
  org_id uuid not null, connection_id uuid not null,
  foreign key(org_id,connection_id) references public.inbox_connections(org_id,id) on delete cascade
);
create index inbox_meta_accounts_connection on public.inbox_meta_accounts(connection_id,org_id);
alter table public.inbox_meta_accounts enable row level security;
alter table public.inbox_meta_accounts force row level security;
revoke all on public.inbox_meta_accounts from public,anon,authenticated,service_role;
insert into private.guardrail_table_rules values
  ('public','inbox_meta_accounts','server_only','{}','{}','Shared Meta webhook account routing; bbn_inbox_worker commands only');
create policy guardrail_session on public.inbox_meta_accounts as restrictive for all to authenticated
  using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));
create policy workspace_sso_session on public.inbox_meta_accounts as restrictive for all to authenticated
  using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id));
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('inbox_meta_accounts','account_id','internal','metadata',false),
  ('inbox_meta_accounts','org_id','internal','metadata',false),
  ('inbox_meta_accounts','connection_id','internal','metadata',false);

-- Called only after the Page token passed the platform test; the latest tested connection owns an account.
create function public.set_inbox_meta_accounts(p_connection uuid,p_accounts text[])
returns void language plpgsql security definer set search_path='' as $$
declare c public.inbox_connections;
begin
  select * into c from public.inbox_connections where id=p_connection and channel='meta';
  if not found then raise exception 'Connection unavailable'; end if;
  delete from public.inbox_meta_accounts where connection_id=p_connection;
  insert into public.inbox_meta_accounts(account_id,org_id,connection_id)
    select distinct a,c.org_id,c.id from unnest(p_accounts) a where a ~ '^[0-9]{1,64}$'
    on conflict(account_id) do update set org_id=excluded.org_id,connection_id=excluded.connection_id;
end $$;

create function public.inbox_meta_route(p_account text)
returns text language sql stable security definer set search_path='' as $$
  select c.webhook_key from public.inbox_meta_accounts m
    join public.inbox_connections c on c.org_id=m.org_id and c.id=m.connection_id
    where m.account_id=p_account and c.enabled and c.status='connected'
$$;

revoke all on function public.set_inbox_meta_accounts(uuid,text[]),public.inbox_meta_route(text) from public,anon,authenticated,service_role;
grant execute on function public.set_inbox_meta_accounts(uuid,text[]),public.inbox_meta_route(text) to bbn_inbox_worker;
