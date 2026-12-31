-- KAN-149: scheduled posts can carry an uploaded video or image from Supabase Storage.
-- Owners/admins upload from the browser to crm-media/<org_id>/<uuid>.<ext>; the publishing worker reads the
-- bytes and sends them to Graph as multipart (Meta cannot fetch a local or private Storage URL).

insert into storage.buckets (id, name, public, file_size_limit, allowed_mime_types)
values ('crm-media', 'crm-media', false, 1073741824,
  array['video/mp4', 'video/quicktime', 'image/jpeg', 'image/png', 'image/webp', 'image/gif'])
on conflict (id) do nothing;

alter table public.crm_publishing_jobs
  add column media_path text check (media_path ~ '^[0-9a-f-]{36}/[0-9a-f-]{36}\.(mp4|mov|jpg|jpeg|png|webp|gif)$'),
  add column media_kind text check (media_kind in ('image', 'video')),
  add constraint crm_publishing_jobs_media_pair check ((media_path is null) = (media_kind is null)),
  -- A post carries at most one attachment: a link, a public image URL or an uploaded file.
  add constraint crm_publishing_jobs_one_attachment check (num_nonnulls(link, image_url, media_path) <= 1),
  add constraint crm_publishing_jobs_media_in_org check (media_path is null or split_part(media_path, '/', 1) = org_id::text);
alter table public.crm_publishing_jobs drop constraint crm_publishing_jobs_check;
alter table public.crm_publishing_jobs drop constraint crm_publishing_jobs_check1;
alter table public.crm_publishing_jobs add constraint crm_publishing_jobs_has_content
  check (btrim(message) <> '' or link is not null or image_url is not null or media_path is not null);

grant insert(media_path, media_kind) on public.crm_publishing_jobs to authenticated;
grant update(media_path, media_kind) on public.crm_publishing_jobs to authenticated;

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
values ('crm_publishing_jobs', 'media_path', 'internal', 'unverified', true),
       ('crm_publishing_jobs', 'media_kind', 'internal', 'unverified', true)
on conflict do nothing;

-- <org_id>/<file>: staff of that org write, CRM agents read, the publishing worker reads every org's files.
create function private.can_access_crm_media(object_name text, write_mode boolean default false)
returns boolean language plpgsql stable set search_path = '' as $$
declare parts text[] := string_to_array(object_name, '/');
begin
  if array_length(parts, 1) <> 2 or parts[1]::uuid is null then return false; end if;
  if write_mode then
    return private.is_org_member(parts[1]::uuid) and private.is_org_staff(parts[1]::uuid)
      and private.has_any_module(parts[1]::uuid, '{crm_inbox}'::text[]);
  end if;
  return private.inbox_agent(parts[1]::uuid) and private.has_any_module(parts[1]::uuid, '{crm_inbox}'::text[]);
exception when invalid_text_representation then
  return false;
end $$;
revoke all on function private.can_access_crm_media(text, boolean) from public, anon, service_role;
grant execute on function private.can_access_crm_media(text, boolean) to authenticated;

create policy crm_media_storage_read on storage.objects for select to authenticated
  using (bucket_id = 'crm-media' and private.can_access_crm_media(name, false));
create policy crm_media_storage_insert on storage.objects for insert to authenticated
  with check (bucket_id = 'crm-media' and owner_id = (select auth.uid())::text and private.can_access_crm_media(name, true));
create policy crm_media_storage_cleanup on storage.objects for delete to authenticated
  using (bucket_id = 'crm-media' and owner_id = (select auth.uid())::text and private.can_access_crm_media(name, true)
    and not exists (select 1 from public.crm_publishing_jobs j where j.media_path = name));

grant usage on schema storage to bbn_inbox_worker;
grant select on storage.objects, storage.buckets to bbn_inbox_worker;
create policy crm_media_worker_read on storage.objects for select to bbn_inbox_worker using (bucket_id = 'crm-media');
create policy crm_media_worker_bucket on storage.buckets for select to bbn_inbox_worker using (id = 'crm-media');

-- Claim returns the media; a post with an upload gets 30 minutes before it counts as interrupted.
create or replace function public.crm_publishing_claim(p_limit integer)
returns jsonb language plpgsql security definer set search_path='' as $$
declare claimed jsonb;
begin
  update public.crm_publishing_jobs set status='failed', updated_at=now(),
      error='การส่งถูกขัดจังหวะ กรุณาตรวจโพสต์บนเพจก่อนสร้างใหม่ / Sending was interrupted; check the Page before posting again'
    where status='publishing' and claimed_at < now() - case when media_path is null then interval '10 minutes' else interval '30 minutes' end;
  with due as (
    select j.id from public.crm_publishing_jobs j
    where j.status='queued' and j.scheduled_at<=now()
    order by j.scheduled_at,j.id limit least(greatest(coalesce(p_limit,5),1),20)
    for update of j skip locked
  ), taken as (
    update public.crm_publishing_jobs j set status='publishing', claimed_at=now(), updated_at=now(), error=null
    from due where j.id=due.id
    returning j.id,j.org_id,j.connection_id,j.message,j.link,j.image_url,j.media_path,j.media_kind,j.first_comment
  )
  select coalesce(jsonb_agg(jsonb_build_object('id',t.id,'connection_key',c.webhook_key,'message',t.message,'link',t.link,'image_url',t.image_url,
      'media_path',t.media_path,'media_kind',t.media_kind,'first_comment',t.first_comment) order by t.id),'[]'::jsonb)
    into claimed
  from taken t join public.inbox_connections c on c.org_id=t.org_id and c.id=t.connection_id;
  return claimed;
end $$;
