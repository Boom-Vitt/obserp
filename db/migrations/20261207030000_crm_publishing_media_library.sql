-- KAN-149: Desk's photo and clip library. Uploaded files stay in crm-media and can be reused; an image post can carry
-- up to 10 images (media_path plus up to 9 in media_more), sent to Graph as unpublished photos attached to one /feed post.

alter table public.crm_publishing_jobs
  add column media_more text[] check (
    media_more is null or (
      cardinality(media_more) between 1 and 9
      and media_kind = 'image'
      -- every extra image is an image file of this org (CHECKs cannot use subqueries, so one anchored regex)
      and array_to_string(media_more, '|') ~ ('^(' || org_id::text || '/[0-9a-f-]{36}\.(jpg|jpeg|png|webp|gif)(\||$))+$')
    )
  );

grant insert(media_more) on public.crm_publishing_jobs to authenticated;
grant update(media_more) on public.crm_publishing_jobs to authenticated;
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
values ('crm_publishing_jobs', 'media_more', 'internal', 'unverified', true)
on conflict do nothing;

-- A file another post still uses (as main or extra image) is not removable from the library.
drop policy crm_media_storage_cleanup on storage.objects;
create policy crm_media_storage_cleanup on storage.objects for delete to authenticated
  using (bucket_id = 'crm-media' and owner_id = (select auth.uid())::text and private.can_access_crm_media(name, true)
    and not exists (select 1 from public.crm_publishing_jobs j where j.media_path = name or name = any(j.media_more)));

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
    returning j.id,j.org_id,j.connection_id,j.message,j.link,j.image_url,j.media_path,j.media_kind,j.media_more,j.first_comment
  )
  select coalesce(jsonb_agg(jsonb_build_object('id',t.id,'connection_key',c.webhook_key,'message',t.message,'link',t.link,'image_url',t.image_url,
      'media_path',t.media_path,'media_kind',t.media_kind,'media_more',t.media_more,'first_comment',t.first_comment) order by t.id),'[]'::jsonb)
    into claimed
  from taken t join public.inbox_connections c on c.org_id=t.org_id and c.id=t.connection_id;
  return claimed;
end $$;
