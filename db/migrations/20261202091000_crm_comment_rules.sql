-- KAN-149: Desk's comment-to-DM bot inside the CRM inbox module. Human administrator applies and verifies this file.
-- Rules belong to an existing Meta inbox connection; webhook work uses only the bbn_inbox_worker commands below.
create table public.crm_comment_rules (
  id uuid primary key default gen_random_uuid(), org_id uuid not null references public.organizations(id) on delete cascade,
  connection_id uuid not null,
  post_id text check(post_id ~ '^[0-9]{1,64}(_[0-9]{1,64})?$'),
  name text not null check(length(btrim(name)) between 1 and 100),
  keywords text[] check(keywords is null or (cardinality(keywords) between 1 and 20 and array_position(keywords,'') is null and length(array_to_string(keywords,','))<=2100)),
  replies text[] not null check(cardinality(replies) between 1 and 5 and array_position(replies,'') is null and length(array_to_string(replies,','))<=1600),
  dm_intro text not null check(length(btrim(dm_intro)) between 1 and 300),
  dm_link text not null check(dm_link ~ '^https://' and length(dm_link)<=2048),
  enabled boolean not null default true,
  created_at timestamptz not null default now(), updated_at timestamptz not null default now(),
  unique(org_id,id),
  foreign key(org_id,connection_id) references public.inbox_connections(org_id,id) on delete cascade
);
create index crm_comment_rules_connection on public.crm_comment_rules(org_id,connection_id);

create table public.crm_comment_events (
  id uuid primary key default gen_random_uuid(), org_id uuid not null, connection_id uuid not null,
  platform text not null check(platform in ('fb','ig')),
  comment_id text not null check(length(comment_id) between 1 and 512),
  post_id text not null check(length(post_id) between 1 and 512),
  author_id text not null check(length(author_id) between 1 and 512),
  author_name text not null default '' check(length(author_name)<=200),
  text text not null default '' check(length(text)<=8000),
  rule_id uuid,
  outcome text not null check(outcome in ('matched','skipped','failed')),
  created_at timestamptz not null default now(),
  unique(connection_id,comment_id),
  foreign key(org_id,connection_id) references public.inbox_connections(org_id,id) on delete cascade,
  foreign key(org_id,rule_id) references public.crm_comment_rules(org_id,id) on delete set null (rule_id)
);
create index crm_comment_events_recent on public.crm_comment_events(org_id,connection_id,created_at desc);
create index crm_comment_events_rule on public.crm_comment_events(org_id,rule_id);

do $$ declare t text; begin
  foreach t in array array['crm_comment_rules','crm_comment_events'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('grant select on public.%I to authenticated',t);
    execute format('create policy crm_comment_read on public.%I for select to authenticated using(private.inbox_agent(org_id))',t);
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()))',t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id))',t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using(private.has_any_module(org_id,''{crm_inbox}''::text[]))',t);
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check(private.has_any_module(org_id,''{crm_inbox}''::text[]))',t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using(private.has_any_module(org_id,''{crm_inbox}''::text[])) with check(private.has_any_module(org_id,''{crm_inbox}''::text[]))',t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using(private.has_any_module(org_id,''{crm_inbox}''::text[]))',t);
    execute format('create policy module_view on public.%I as restrictive for select to authenticated using(private.has_module_action(org_id,''crm_inbox'',''access''))',t);
    execute format('create trigger guard_tenant_identity before update on public.%I for each row execute function private.guard_tenant_identity()',t);
    execute format('create trigger guard_module_action before insert or update or delete on public.%I for each row execute function private.guard_module_action()',t);
    insert into private.guardrail_table_rules values('public',t,'module','{crm_inbox}','{crm_inbox}','CRM comment bot; owner/admin rule writes, worker-only events');
  end loop;
end $$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,case when c.relname='crm_comment_events' then 'personal' else 'internal' end,'unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r' and c.relname in ('crm_comment_rules','crm_comment_events') on conflict do nothing;

-- Rule writes: owner/admin only. Events are written only by the worker commands.
grant insert,update,delete on public.crm_comment_rules to authenticated;
create policy crm_comment_rules_insert on public.crm_comment_rules for insert to authenticated with check(private.is_org_member(org_id) and private.is_org_staff(org_id));
create policy crm_comment_rules_update on public.crm_comment_rules for update to authenticated using(private.is_org_member(org_id) and private.is_org_staff(org_id)) with check(private.is_org_member(org_id) and private.is_org_staff(org_id));
create policy crm_comment_rules_delete on public.crm_comment_rules for delete to authenticated using(private.is_org_member(org_id) and private.is_org_staff(org_id));

-- Enabled rules of a live Meta connection, post-scoped rules first; the first match wins.
create function public.crm_comment_rules_for(p_connection uuid,p_revision uuid)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare c public.inbox_connections;
begin
  select * into c from public.inbox_connections where id=p_connection and revision=p_revision and channel='meta' and enabled and status='connected';
  if not found then raise exception 'Connection unavailable' using errcode='42501'; end if;
  return coalesce((select jsonb_agg(jsonb_build_object('id',r.id,'post_id',r.post_id,'keywords',r.keywords,'replies',r.replies,'dm_intro',r.dm_intro,'dm_link',r.dm_link)
    order by r.post_id is null,r.created_at,r.id) from public.crm_comment_rules r where r.org_id=c.org_id and r.connection_id=c.id and r.enabled),'[]'::jsonb);
end $$;

-- Idempotency: true only for the first delivery of a comment; Meta retries return false.
create function public.crm_comment_record(p_connection uuid,p_revision uuid,p_event jsonb)
returns boolean language plpgsql security definer set search_path='' as $$
declare c public.inbox_connections; inserted uuid; rule uuid;
begin
  select * into c from public.inbox_connections where id=p_connection and revision=p_revision and channel='meta' and enabled and status='connected';
  if not found then raise exception 'Connection unavailable' using errcode='42501'; end if;
  if p_event is null or jsonb_typeof(p_event)<>'object' or octet_length(p_event::text)>65536 then raise exception 'Invalid comment event'; end if;
  rule:=nullif(p_event->>'rule_id','')::uuid;
  insert into public.crm_comment_events(org_id,connection_id,platform,comment_id,post_id,author_id,author_name,text,rule_id,outcome)
    values(c.org_id,c.id,p_event->>'platform',p_event->>'comment_id',p_event->>'post_id',p_event->>'author_id',coalesce(p_event->>'author_name',''),coalesce(p_event->>'text',''),rule,
      case when rule is null then 'skipped' else 'matched' end)
    on conflict(connection_id,comment_id) do nothing returning id into inserted;
  return inserted is not null;
end $$;

create function public.crm_comment_fail(p_connection uuid,p_comment text)
returns void language plpgsql security definer set search_path='' as $$
begin
  update public.crm_comment_events set outcome='failed' where connection_id=p_connection and comment_id=p_comment and outcome='matched';
end $$;

revoke all on function public.crm_comment_rules_for(uuid,uuid),public.crm_comment_record(uuid,uuid,jsonb),public.crm_comment_fail(uuid,text) from public,anon,authenticated,service_role;
grant execute on function public.crm_comment_rules_for(uuid,uuid),public.crm_comment_record(uuid,uuid,jsonb),public.crm_comment_fail(uuid,text) to bbn_inbox_worker;
