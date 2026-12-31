-- KAN-149: Desk's scheduled Facebook Page posts inside the CRM inbox module. Human administrator applies and verifies this file.
-- Owners/admins queue, edit and cancel posts; only bbn_inbox_worker commands claim due posts and record results.
-- A claimed post never returns to the queue: an interrupted send is marked failed for a person to check the Page.
create table public.crm_publishing_jobs (
  id uuid primary key default gen_random_uuid(), org_id uuid not null references public.organizations(id) on delete cascade,
  connection_id uuid not null,
  message text not null default '' check(length(message)<=5000),
  link text check(link ~ '^https://' and length(link)<=2048),
  image_url text check(image_url ~ '^https://' and length(image_url)<=2048),
  scheduled_at timestamptz not null,
  status text not null default 'queued' check(status in ('queued','publishing','published','failed','cancelled')),
  post_id text check(post_id ~ '^[0-9]{1,64}_[0-9]{1,64}$'),
  error text check(length(error)<=500),
  first_comment text check(length(btrim(first_comment)) between 1 and 2000),
  first_comment_status text check(first_comment_status in ('pending','sent','failed')),
  created_by uuid not null default auth.uid(),
  claimed_at timestamptz, published_at timestamptz,
  created_at timestamptz not null default now(), updated_at timestamptz not null default now(),
  check(link is null or image_url is null),
  check(btrim(message)<>'' or link is not null or image_url is not null),
  unique(org_id,id),
  foreign key(org_id,connection_id) references public.inbox_connections(org_id,id) on delete cascade
);
create index crm_publishing_jobs_due on public.crm_publishing_jobs(scheduled_at) where status='queued';
create index crm_publishing_jobs_org on public.crm_publishing_jobs(org_id,scheduled_at desc);

alter table public.crm_publishing_jobs enable row level security;
alter table public.crm_publishing_jobs force row level security;
revoke all on public.crm_publishing_jobs from public,anon,authenticated,service_role;
grant select on public.crm_publishing_jobs to authenticated;
create policy crm_publishing_read on public.crm_publishing_jobs for select to authenticated using(private.inbox_agent(org_id));
create policy guardrail_session on public.crm_publishing_jobs as restrictive for all to authenticated using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));
create policy workspace_sso_session on public.crm_publishing_jobs as restrictive for all to authenticated using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id));
create policy guardrail_module_read on public.crm_publishing_jobs as restrictive for select to authenticated using(private.has_any_module(org_id,'{crm_inbox}'::text[]));
create policy guardrail_module_insert on public.crm_publishing_jobs as restrictive for insert to authenticated with check(private.has_any_module(org_id,'{crm_inbox}'::text[]));
create policy guardrail_module_update on public.crm_publishing_jobs as restrictive for update to authenticated using(private.has_any_module(org_id,'{crm_inbox}'::text[])) with check(private.has_any_module(org_id,'{crm_inbox}'::text[]));
create policy module_view on public.crm_publishing_jobs as restrictive for select to authenticated using(private.has_module_action(org_id,'crm_inbox','access'));
create trigger guard_tenant_identity before update on public.crm_publishing_jobs for each row execute function private.guard_tenant_identity();
create trigger guard_module_action before insert or update or delete on public.crm_publishing_jobs for each row execute function private.guard_module_action();
insert into private.guardrail_table_rules values('public','crm_publishing_jobs','module','{crm_inbox}','{crm_inbox}','CRM scheduled posts; owner/admin queue writes, worker-only publishing results');

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'internal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r' and c.relname='crm_publishing_jobs' on conflict do nothing;

-- Owner/admin writes: only content and schedule columns, only while queued, and only to queued or cancelled.
grant insert(org_id,connection_id,message,link,image_url,scheduled_at,first_comment) on public.crm_publishing_jobs to authenticated;
grant update(connection_id,message,link,image_url,scheduled_at,first_comment,status,updated_at) on public.crm_publishing_jobs to authenticated;
create policy crm_publishing_insert on public.crm_publishing_jobs for insert to authenticated
  with check(private.is_org_member(org_id) and private.is_org_staff(org_id) and created_by=(select auth.uid()) and status='queued');
create policy crm_publishing_update on public.crm_publishing_jobs for update to authenticated
  using(private.is_org_member(org_id) and private.is_org_staff(org_id) and status='queued')
  with check(private.is_org_member(org_id) and private.is_org_staff(org_id) and status in ('queued','cancelled'));

-- Due posts of enabled Meta connections move to 'publishing' exactly once (row locks skip a concurrent claimer).
create function public.crm_publishing_claim(p_limit integer)
returns jsonb language plpgsql security definer set search_path='' as $$
declare claimed jsonb;
begin
  update public.crm_publishing_jobs set status='failed', updated_at=now(),
      error='การส่งถูกขัดจังหวะ กรุณาตรวจโพสต์บนเพจก่อนสร้างใหม่ / Sending was interrupted; check the Page before posting again'
    where status='publishing' and claimed_at<now()-interval '10 minutes';
  with due as (
    select j.id from public.crm_publishing_jobs j
    where j.status='queued' and j.scheduled_at<=now()
    order by j.scheduled_at,j.id limit least(greatest(coalesce(p_limit,5),1),20)
    for update of j skip locked
  ), taken as (
    update public.crm_publishing_jobs j set status='publishing', claimed_at=now(), updated_at=now(), error=null
    from due where j.id=due.id
    returning j.id,j.org_id,j.connection_id,j.message,j.link,j.image_url,j.first_comment
  )
  select coalesce(jsonb_agg(jsonb_build_object('id',t.id,'connection_key',c.webhook_key,'message',t.message,'link',t.link,'image_url',t.image_url,'first_comment',t.first_comment) order by t.id),'[]'::jsonb)
    into claimed
  from taken t join public.inbox_connections c on c.org_id=t.org_id and c.id=t.connection_id;
  return claimed;
end $$;

-- The post result is stored before any first comment is attempted.
create function public.crm_publishing_finish(p_job uuid,p_post_id text,p_error text)
returns void language plpgsql security definer set search_path='' as $$
begin
  if (p_post_id is null)=(p_error is null) then raise exception 'Exactly one of post id or error'; end if;
  update public.crm_publishing_jobs set updated_at=now(),
      status=case when p_post_id is null then 'failed' else 'published' end,
      post_id=p_post_id, error=left(p_error,500),
      published_at=case when p_post_id is null then null else now() end,
      first_comment_status=case when p_post_id is not null and first_comment is not null then 'pending' end
    where id=p_job and status='publishing';
  if not found then raise exception 'Job is not publishing'; end if;
end $$;

create function public.crm_publishing_comment(p_job uuid,p_error text)
returns void language plpgsql security definer set search_path='' as $$
begin
  update public.crm_publishing_jobs set updated_at=now(),
      first_comment_status=case when p_error is null then 'sent' else 'failed' end, error=left(p_error,500)
    where id=p_job and status='published' and first_comment_status='pending';
end $$;

revoke all on function public.crm_publishing_claim(integer),public.crm_publishing_finish(uuid,text,text),public.crm_publishing_comment(uuid,text) from public,anon,authenticated,service_role;
grant execute on function public.crm_publishing_claim(integer),public.crm_publishing_finish(uuid,text,text),public.crm_publishing_comment(uuid,text) to bbn_inbox_worker;
