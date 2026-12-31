-- #358. Stage screened examples separately from approved training sets.
begin;
create table public.data_factory_ingest_queue (
 id uuid primary key default gen_random_uuid(), org_id uuid not null references public.organizations on delete cascade,
 source_kind text not null check(source_kind in ('chat','external_api','upload','correction')),
 bot_id uuid, bot_version int, source_role_scope jsonb not null default '[]' check(jsonb_typeof(source_role_scope)='array'),
 source_branch_code text, is_owner_private boolean not null default false,
 status text not null default 'staging' check(status in ('staging','approved','rejected','excluded','correction_needed')),
 redacted_prompt text not null, redacted_reply text not null, corrected_reply text,
 tool_verified boolean not null default false, prompt_sha256 text not null check(prompt_sha256 ~ '^[0-9a-f]{64}$'),
 created_by uuid default auth.uid(), reviewed_by uuid, created_at timestamptz not null default now(), updated_at timestamptz not null default now(),
 foreign key(org_id,bot_id) references public.ai_bots(org_id,id) on delete cascade
);
create index factory_inbox on public.data_factory_ingest_queue(org_id,bot_id,status,created_at desc);

create table public.data_factory_connectors (
 id uuid primary key default gen_random_uuid(), org_id uuid not null references public.organizations on delete cascade,
 name text not null, kind text not null check(kind in ('rest_pull','webhook_push')), endpoint_url text,
 auth_header_name text, encrypted_secret text, webhook_secret_hash text, allowed_cidr_override text, target_bot_id uuid,
 enabled boolean not null default true, last_sync_at timestamptz, last_status text, last_imported_count integer not null default 0,
 created_by uuid not null default auth.uid(), created_at timestamptz not null default now(),
 check(kind <> 'rest_pull' or (endpoint_url is not null and endpoint_url ~ '^https://')),
 foreign key(org_id,target_bot_id) references public.ai_bots(org_id,id) on delete cascade
);
create index factory_connector_bot on public.data_factory_connectors(org_id,target_bot_id);

do $$
declare t text;
begin
 foreach t in array array['data_factory_ingest_queue','data_factory_connectors'] loop
  execute format('alter table public.%I enable row level security',t);
  execute format('alter table public.%I force row level security',t);
  execute format('revoke all on public.%I from public, anon, authenticated, service_role',t);
  execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))',t);
  execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[])) with check (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[]))',t);
  insert into public.rls_table_registry values(t);
  insert into private.guardrail_table_rules values('public',t,'shared','{}','{}','AI governance with explicit organization and role policies');
  insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
   select t,column_name,case when column_name in ('user_id','created_by','approved_by','updated_by','reviewed_by','dedup_hash','comment','correction_note','redacted_prompt','redacted_reply','corrected_reply','encrypted_secret','webhook_secret_hash','task_key') then 'personal' else 'internal' end,'unverified',true
   from information_schema.columns where table_schema='public' and table_name=t on conflict do nothing;
 end loop;
end $$;

create function private.factory_orgs(capability text) returns uuid[] language sql stable security definer set search_path='' as $$
 select private.governance_orgs('{owner}') || array(
  select p.org_id from public.workspace_it_policies p
  where p.org_id=any(private.governance_orgs('{technology_ops}')) and case capability
   when 'train' then p.it_can_train_bots
   when 'chat' then p.it_can_train_bots and p.it_can_view_staff_chats_redacted
   when 'publish' then p.it_can_train_bots and p.it_can_publish_bots_without_owner
   when 'api' then p.it_can_manage_external_apis else false end)
$$;
revoke all on function private.factory_orgs(text) from public,anon,service_role;
grant execute on function private.factory_orgs(text) to authenticated;

create function private.factory_owner_privacy() returns trigger language plpgsql set search_path='' as $$
begin
 if tg_op='INSERT' then
  if new.source_kind in ('chat','correction') and new.org_id=any(private.governance_orgs('{owner}')) then new.is_owner_private:=true; end if;
 elsif new.is_owner_private is distinct from old.is_owner_private and not (old.org_id=any(private.governance_orgs('{owner}'))) then
  raise insufficient_privilege;
 end if;
 return new;
end $$;
revoke all on function private.factory_owner_privacy() from public,anon,authenticated,service_role;
create trigger factory_owner_privacy before insert or update on public.data_factory_ingest_queue for each row execute function private.factory_owner_privacy();

grant select,insert,update(status,corrected_reply,is_owner_private,reviewed_by,updated_at) on public.data_factory_ingest_queue to authenticated;
create policy stage_examples on public.data_factory_ingest_queue for insert to authenticated with check(
 created_by=(select auth.uid()) and org_id=any((select private.member_org_ids())::uuid[])
 and ((source_kind in ('chat','correction') and status in ('staging','correction_needed'))
 or (source_kind='external_api' and status='staging' and org_id=any((select private.factory_orgs('api'))::uuid[]))
 or (source_kind='upload' and status='staging' and org_id=any((select private.factory_orgs('train'))::uuid[]))));
do $$
declare visible constant text := $p$
 org_id=any((select private.governance_orgs('{owner}'))::uuid[]) or
 (not is_owner_private and org_id=any((select private.factory_orgs('train'))::uuid[])
 and (source_kind not in ('chat','correction') or org_id=any((select private.factory_orgs('chat'))::uuid[]))
 and (bot_id is null or bot_id=any((select private.ai_bot_access_ids('read'))::uuid[])))
$p$;
begin
 execute format('create policy view_examples on public.data_factory_ingest_queue for select to authenticated using(%s)',visible);
 execute format('create policy review_examples on public.data_factory_ingest_queue for update to authenticated using(%s) with check(%s)',visible,visible);
end $$;

grant select,insert,delete,update(last_sync_at,last_status,last_imported_count) on public.data_factory_connectors to authenticated;
create policy manage_connectors on public.data_factory_connectors for all to authenticated
 using(org_id=any((select private.factory_orgs('api'))::uuid[]) and (allowed_cidr_override is null or org_id=any((select private.governance_orgs('{owner}'))::uuid[])))
 with check(org_id=any((select private.factory_orgs('api'))::uuid[]) and (allowed_cidr_override is null or org_id=any((select private.governance_orgs('{owner}'))::uuid[])));
create policy create_connector on public.data_factory_connectors as restrictive for insert to authenticated with check(created_by=(select auth.uid()));

-- A signed webhook has no user session. Only the existing isolated worker role
-- may retrieve ciphertext or stage screened examples for an enabled connector.
create function public.factory_webhook(p_id uuid,p_items jsonb default null) returns jsonb language plpgsql security definer set search_path='' as $$
declare c public.data_factory_connectors; n int;
begin
 select * into c from public.data_factory_connectors where id=p_id and enabled and kind='webhook_push';
 if not found then return null; end if;
 if p_items is null then return jsonb_build_object('org_id',c.org_id,'encrypted_secret',c.encrypted_secret); end if;
 insert into public.data_factory_ingest_queue(org_id,source_kind,bot_id,created_by,redacted_prompt,redacted_reply,prompt_sha256)
 select c.org_id,'external_api',c.target_bot_id,c.created_by,x->>'redacted_prompt',x->>'redacted_reply',x->>'prompt_sha256' from jsonb_array_elements(p_items) x;
 get diagnostics n = row_count;
 update public.data_factory_connectors set last_sync_at=now(),last_status='ok',last_imported_count=n where id=c.id;
 return to_jsonb(n);
end $$;
revoke all on function public.factory_webhook(uuid,jsonb) from public,anon,authenticated,service_role;
grant execute on function public.factory_webhook(uuid,jsonb) to bbn_inbox_worker;
commit;
