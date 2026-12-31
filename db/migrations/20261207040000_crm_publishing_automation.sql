-- KAN-149: Desk's "ตอบคอมเมนต์และส่ง DM" on a scheduled post. The composer stores the rule settings on the job;
-- the comment-bot rule is created only after the post is published, bound to its real post id. A rule saved earlier
-- would have no post id, which the bot reads as "every post".

alter table public.crm_publishing_jobs add column auto_rule jsonb check (auto_rule is null or jsonb_typeof(auto_rule) = 'object');
grant insert(auto_rule) on public.crm_publishing_jobs to authenticated;
grant update(auto_rule) on public.crm_publishing_jobs to authenticated;
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
values ('crm_publishing_jobs', 'auto_rule', 'internal', 'unverified', true)
on conflict do nothing;

-- Worker-only: after crm_publishing_finish records the post, turn the job's auto_rule into an enabled rule for that post.
-- A no-op for jobs without automation; the rules table's CHECKs validate the stored settings again.
create function public.crm_publishing_attach_rule(p_job uuid)
returns uuid language plpgsql security definer set search_path='' as $$
declare j public.crm_publishing_jobs; rule_id uuid;
begin
  select * into j from public.crm_publishing_jobs where id = p_job and status = 'published' and post_id is not null and auto_rule is not null;
  if not found then return null; end if;
  insert into public.crm_comment_rules (org_id, connection_id, post_id, name, keywords, replies, dm_intro, dm_link, enabled)
  values (j.org_id, j.connection_id, j.post_id, j.auto_rule->>'name',
    nullif(array(select jsonb_array_elements_text(coalesce(j.auto_rule->'keywords', '[]'::jsonb))), '{}'::text[]),
    array(select jsonb_array_elements_text(j.auto_rule->'replies')), j.auto_rule->>'dm_intro', j.auto_rule->>'dm_link', true)
  returning id into rule_id;
  update public.crm_publishing_jobs set auto_rule = null, updated_at = now() where id = p_job;
  return rule_id;
end $$;
revoke all on function public.crm_publishing_attach_rule(uuid) from public, anon, authenticated, service_role;
grant execute on function public.crm_publishing_attach_rule(uuid) to bbn_inbox_worker;

-- The claim tells the worker which posts carry automation, so only those make the extra call.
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
    returning j.id,j.org_id,j.connection_id,j.message,j.link,j.image_url,j.media_path,j.media_kind,j.media_more,j.first_comment,j.auto_rule
  )
  select coalesce(jsonb_agg(jsonb_build_object('id',t.id,'connection_key',c.webhook_key,'message',t.message,'link',t.link,'image_url',t.image_url,
      'media_path',t.media_path,'media_kind',t.media_kind,'media_more',t.media_more,'first_comment',t.first_comment,'automation',t.auto_rule is not null) order by t.id),'[]'::jsonb)
    into claimed
  from taken t join public.inbox_connections c on c.org_id=t.org_id and c.id=t.connection_id;
  return claimed;
end $$;
