-- KAN-149: Desk's audience stats and post-timing pages inside the CRM inbox module. Human administrator applies and verifies this file.
-- Inbox agents read; only the bbn_inbox_worker sync commands below write. Old rows are pruned on every sync.
create table public.crm_audience_snapshots (
  org_id uuid not null, connection_id uuid not null,
  platform text not null check(platform in ('fb','ig')),
  captured_on date not null,
  followers integer check(followers>=0),
  demographics jsonb not null default '{}'::jsonb check(jsonb_typeof(demographics)='object' and octet_length(demographics::text)<=32768),
  primary key(connection_id,platform,captured_on),
  foreign key(org_id,connection_id) references public.inbox_connections(org_id,id) on delete cascade
);
create index crm_audience_snapshots_org on public.crm_audience_snapshots(org_id,captured_on desc);

create table public.crm_audience_posts (
  org_id uuid not null, connection_id uuid not null,
  platform text not null check(platform in ('fb','ig')),
  post_id text not null check(post_id ~ '^[0-9]{1,64}(_[0-9]{1,64})?$'),
  published_at timestamptz not null,
  title text not null default '' check(length(title)<=200),
  url text check(url is null or (url ~ '^https://' and length(url)<=2048)),
  reactions integer not null default 0 check(reactions>=0),
  comments integer not null default 0 check(comments>=0),
  shares integer not null default 0 check(shares>=0),
  updated_at timestamptz not null default now(),
  primary key(connection_id,post_id),
  foreign key(org_id,connection_id) references public.inbox_connections(org_id,id) on delete cascade
);
create index crm_audience_posts_org on public.crm_audience_posts(org_id,published_at desc);

create table public.crm_audience_sync (
  org_id uuid not null, connection_id uuid primary key,
  synced_at timestamptz not null default now(),
  error text check(error is null or length(error)<=300),
  foreign key(org_id,connection_id) references public.inbox_connections(org_id,id) on delete cascade
);

do $$ declare t text; begin
  foreach t in array array['crm_audience_snapshots','crm_audience_posts','crm_audience_sync'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('grant select on public.%I to authenticated',t);
    execute format('create policy crm_audience_read on public.%I for select to authenticated using(private.inbox_agent(org_id))',t);
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()))',t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id))',t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using(private.has_any_module(org_id,''{crm_inbox}''::text[]))',t);
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check(private.has_any_module(org_id,''{crm_inbox}''::text[]))',t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using(private.has_any_module(org_id,''{crm_inbox}''::text[])) with check(private.has_any_module(org_id,''{crm_inbox}''::text[]))',t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using(private.has_any_module(org_id,''{crm_inbox}''::text[]))',t);
    execute format('create policy module_view on public.%I as restrictive for select to authenticated using(private.has_module_action(org_id,''crm_inbox'',''access''))',t);
    execute format('create trigger guard_tenant_identity before update on public.%I for each row execute function private.guard_tenant_identity()',t);
    execute format('create trigger guard_module_action before insert or update or delete on public.%I for each row execute function private.guard_module_action()',t);
    insert into private.guardrail_table_rules values('public',t,'module','{crm_inbox}','{crm_inbox}','CRM audience stats; worker-only writes');
  end loop;
end $$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'internal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r' and c.relname in ('crm_audience_snapshots','crm_audience_posts','crm_audience_sync') on conflict do nothing;

-- Webhook keys of the Meta connections the sync visits; credentials are then read with inbox_worker_connection.
create function public.crm_audience_connections()
returns text[] language sql stable security definer set search_path='' as $$
  select coalesce(array_agg(webhook_key order by id),'{}') from public.inbox_connections where channel='meta' and enabled and status='connected';
$$;

-- One sync result: today's (Asia/Bangkok) snapshot per platform, recent posts, status; then retention cleanup.
create function public.crm_audience_save(p_connection uuid,p_revision uuid,p_data jsonb)
returns void language plpgsql security definer set search_path='' as $$
declare c public.inbox_connections; today date:=(now() at time zone 'Asia/Bangkok')::date;
begin
  select * into c from public.inbox_connections where id=p_connection and revision=p_revision and channel='meta' and enabled and status='connected';
  if not found then raise exception 'Connection unavailable' using errcode='42501'; end if;
  if p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>524288
    or jsonb_typeof(coalesce(p_data->'snapshots','[]'))<>'array' or jsonb_typeof(coalesce(p_data->'posts','[]'))<>'array' then raise exception 'Invalid audience data'; end if;
  insert into public.crm_audience_snapshots(org_id,connection_id,platform,captured_on,followers,demographics)
    select c.org_id,c.id,s.platform,today,s.followers,coalesce(s.demographics,'{}')
    from jsonb_to_recordset(coalesce(p_data->'snapshots','[]')) as s(platform text,followers integer,demographics jsonb)
    on conflict(connection_id,platform,captured_on) do update set followers=coalesce(excluded.followers,crm_audience_snapshots.followers),
      demographics=crm_audience_snapshots.demographics||excluded.demographics;
  insert into public.crm_audience_posts(org_id,connection_id,platform,post_id,published_at,title,url,reactions,comments,shares)
    select c.org_id,c.id,p.platform,p.post_id,p.published_at,left(coalesce(p.title,''),200),p.url,coalesce(p.reactions,0),coalesce(p.comments,0),coalesce(p.shares,0)
    from jsonb_to_recordset(coalesce(p_data->'posts','[]')) as p(platform text,post_id text,published_at timestamptz,title text,url text,reactions integer,comments integer,shares integer)
    on conflict(connection_id,post_id) do update set title=excluded.title,url=excluded.url,reactions=excluded.reactions,comments=excluded.comments,shares=excluded.shares,updated_at=now();
  insert into public.crm_audience_sync(org_id,connection_id,synced_at,error) values(c.org_id,c.id,now(),left(nullif(p_data->>'error',''),300))
    on conflict(connection_id) do update set synced_at=excluded.synced_at,error=excluded.error;
  delete from public.crm_audience_snapshots where connection_id=c.id and captured_on<today-400;
  delete from public.crm_audience_posts where connection_id=c.id and published_at<now()-interval '180 days';
end $$;

revoke all on function public.crm_audience_connections(),public.crm_audience_save(uuid,uuid,jsonb) from public,anon,authenticated,service_role;
grant execute on function public.crm_audience_connections(),public.crm_audience_save(uuid,uuid,jsonb) to bbn_inbox_worker;
