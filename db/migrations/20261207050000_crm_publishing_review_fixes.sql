-- KAN-149 review fixes for scheduled posts.

-- 1. An automation with no keywords ("every comment") stores keywords as JSON null; jsonb_array_elements_text on a
--    scalar raised, so its rule was never created. Only expand keywords when they are an array.
create or replace function public.crm_publishing_attach_rule(p_job uuid)
returns uuid language plpgsql security definer set search_path='' as $$
declare j public.crm_publishing_jobs; rule_id uuid;
begin
  select * into j from public.crm_publishing_jobs where id = p_job and status = 'published' and post_id is not null and auto_rule is not null;
  if not found then return null; end if;
  insert into public.crm_comment_rules (org_id, connection_id, post_id, name, keywords, replies, dm_intro, dm_link, enabled)
  values (j.org_id, j.connection_id, j.post_id, j.auto_rule->>'name',
    case when jsonb_typeof(j.auto_rule->'keywords') = 'array'
      then nullif(array(select jsonb_array_elements_text(j.auto_rule->'keywords')), '{}'::text[]) end,
    array(select jsonb_array_elements_text(j.auto_rule->'replies')), j.auto_rule->>'dm_intro', j.auto_rule->>'dm_link', true)
  returning id into rule_id;
  update public.crm_publishing_jobs set auto_rule = null, updated_at = now() where id = p_job;
  return rule_id;
end $$;

-- 2. array_to_string skips NULL elements and the separator group allowed a trailing empty one, so media_more could
--    carry NULL or '' entries that broke the worker's claim parsing. Refuse both, as crm_comment_rules does.
do $$ declare c text; begin
  select conname into c from pg_constraint
    where conrelid = 'public.crm_publishing_jobs'::regclass and contype = 'c' and pg_get_constraintdef(oid) like '%media_more%';
  execute format('alter table public.crm_publishing_jobs drop constraint %I', c);
end $$;
alter table public.crm_publishing_jobs add constraint crm_publishing_jobs_media_more_check check (
  media_more is null or (
    cardinality(media_more) between 1 and 9
    and array_position(media_more, null) is null
    and array_position(media_more, '') is null
    and media_kind = 'image'
    and array_to_string(media_more, '|') ~ ('^(' || org_id::text || '/[0-9a-f-]{36}\.(jpg|jpeg|png|webp|gif))(\|' || org_id::text || '/[0-9a-f-]{36}\.(jpg|jpeg|png|webp|gif))*$')
  )
);
