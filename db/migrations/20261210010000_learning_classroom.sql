-- Learn as a classroom: course covers, video lessons stored in the local drive, and a workspace
-- instructor (owner/admin) who writes the workspace's own courses. Platform courses (org_id null)
-- stay migration-only. Tables remain server-only; everything goes through these functions.

-- Drive keeps lesson videos. The bytes are checked by signature on upload (lib/drive/model.ts).
alter table public.drive_file_versions drop constraint drive_file_versions_content_type_check;
alter table public.drive_file_versions add constraint drive_file_versions_content_type_check check(content_type in (
  'application/pdf','image/jpeg','image/png','image/webp','text/plain','text/csv',
  'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
  'application/vnd.openxmlformats-officedocument.presentationml.presentation',
  'text/html','application/zip','video/mp4','video/webm','video/quicktime'));

alter table public.learning_courses
  add column cover_url text check (cover_url ~ '^https://' and length(cover_url) <= 2000),
  add column cover_drive_file_id uuid references public.drive_files(id) on delete set null;
create index learning_courses_cover_file on public.learning_courses(cover_drive_file_id);

-- A drive file an instructor may attach: in this workspace, not trashed, latest version of the wanted kind,
-- visible to the instructor, and outside sensitive folders (attaching shows it to every member).
create function private.learning_linkable_file(p_org_id uuid, p_file_id uuid, p_type_prefix text)
returns boolean language sql stable security definer set search_path = '' as $$
  select exists(select 1 from public.drive_files f
    where f.org_id = p_org_id and f.id = p_file_id and f.trashed_at is null
      and (f.folder_id is null or private.drive_sensitive_folder(p_org_id, f.folder_id) is null)
      and private.drive_file_level(p_org_id, f.id) >= 1
      and (select v.content_type from public.drive_file_versions v where v.org_id = p_org_id and v.file_id = f.id order by v.version desc limit 1) like p_type_prefix || '%');
$$;

-- The drive file a course or lesson points at, while it is still in the drive.
create function private.learning_live_file(p_org_id uuid, p_file_id uuid)
returns uuid language sql stable security definer set search_path = '' as $$
  select f.id from public.drive_files f where p_org_id is not null and f.org_id = p_org_id and f.id = p_file_id and f.trashed_at is null;
$$;

create or replace function public.learning_catalog(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path = '' as $$
declare actor uuid := (select auth.uid());
begin
  if actor is null or not private.is_org_member(p_org_id) then raise exception 'Workspace membership required' using errcode = '42501'; end if;
  return jsonb_build_object('courses', coalesce((
    select jsonb_agg(jsonb_build_object(
      'id', c.id, 'platform', c.org_id is null, 'track', c.track, 'module_key', c.module_key, 'sort', c.sort,
      'title_th', c.title_th, 'title_en', c.title_en, 'summary_th', c.summary_th, 'summary_en', c.summary_en,
      'cover_url', c.cover_url, 'cover_drive_file_id', private.learning_live_file(c.org_id, c.cover_drive_file_id),
      'lessons', coalesce((
        select jsonb_agg(jsonb_build_object(
          'id', l.id, 'sort', l.sort, 'stage', l.stage, 'kind', l.kind,
          'title_th', l.title_th, 'title_en', l.title_en, 'body_th', l.body_th, 'body_en', l.body_en,
          'video_url', l.video_url,
          -- Played through /learn/media, which checks this same visibility again.
          'drive_file_id', private.learning_live_file(c.org_id, l.drive_file_id),
          'duration_s', l.duration_s, 'practice_check', l.practice_check,
          'question_count', (select count(*) from public.learning_quiz_questions q where q.lesson_id = l.id),
          'progress', (select jsonb_build_object('status', p.status, 'video_position_s', p.video_position_s, 'best_score', p.best_score,
              'started_at', p.started_at, 'updated_at', p.updated_at, 'completed_at', p.completed_at)
            from public.learning_progress p where p.org_id = p_org_id and p.user_id = actor and p.lesson_id = l.id)
        ) order by l.sort, l.id) from public.learning_lessons l where l.course_id = c.id and l.published), '[]'::jsonb)
    ) order by c.org_id is not null, c.sort, c.id)
    from public.learning_courses c where c.published and (c.org_id is null or c.org_id = p_org_id)), '[]'::jsonb));
end;
$$;

-- v1 fixes: video progress applies to any lesson with a video (an article lesson may carry one), the 80%
-- rule only to videos that report their position, and a video lesson without its video completes as an article.
create or replace function public.learning_command(p_org_id uuid, p_input jsonb)
returns jsonb language plpgsql volatile security definer set search_path = '' as $$
declare actor uuid := (select auth.uid()); op text := p_input->>'operation'; l public.learning_lessons;
  p public.learning_progress; answers jsonb; results jsonb; n_correct integer; n_total integer; pct integer; pass boolean;
  pos integer; has_video boolean; trackable boolean; course_org uuid;
begin
  if actor is null or not private.is_org_member(p_org_id) then raise exception 'Workspace membership required' using errcode = '42501'; end if;
  if p_input is null or jsonb_typeof(p_input) <> 'object' or octet_length(p_input::text) > 16384 then raise exception 'Invalid input' using errcode = '22023'; end if;
  if coalesce(p_input->>'lesson_id', '') !~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' then raise exception 'Invalid lesson' using errcode = '22023'; end if;
  l := private.learning_visible_lesson(p_org_id, (p_input->>'lesson_id')::uuid);
  if l.id is null then raise exception 'Lesson not found' using errcode = '22023'; end if;
  select c.org_id into course_org from public.learning_courses c where c.id = l.course_id;
  has_video := l.video_url is not null or private.learning_live_file(course_org, l.drive_file_id) is not null;
  -- YouTube/Vimeo play in an embedded frame that reports no position, so only files count toward the 80% rule.
  trackable := private.learning_live_file(course_org, l.drive_file_id) is not null
    or (l.video_url is not null and l.video_url !~* '^https://([a-z0-9-]+\.)?(youtube\.com|youtu\.be|vimeo\.com)/');
  -- One row lock per learner and lesson serializes retries across tabs and devices.
  insert into public.learning_progress(org_id, user_id, lesson_id) values (p_org_id, actor, l.id) on conflict do nothing;
  select * into p from public.learning_progress where org_id = p_org_id and user_id = actor and lesson_id = l.id for update;

  if op = 'start' then
    update public.learning_progress set updated_at = now() where org_id = p_org_id and user_id = actor and lesson_id = l.id returning * into p;
    return jsonb_build_object('ok', true, 'progress', to_jsonb(p) - 'org_id' - 'user_id',
      'questions', case when l.kind = 'quiz' then coalesce((select jsonb_agg(jsonb_build_object('id', q.id, 'prompt_th', q.prompt_th, 'prompt_en', q.prompt_en,
        'choices_th', q.choices_th, 'choices_en', q.choices_en) order by q.sort, q.id) from public.learning_quiz_questions q where q.lesson_id = l.id), '[]'::jsonb) end);

  elsif op = 'video_progress' then
    if not has_video or jsonb_typeof(p_input->'position_s') is distinct from 'number' or (p_input->>'position_s') !~ '^[0-9]{1,5}$' then
      raise exception 'Invalid position' using errcode = '22023'; end if;
    pos := least((p_input->>'position_s')::integer, coalesce(l.duration_s, 86400));
    update public.learning_progress set video_position_s = greatest(video_position_s, pos), updated_at = now()
      where org_id = p_org_id and user_id = actor and lesson_id = l.id returning * into p;

  elsif op = 'submit_quiz' then
    if l.kind <> 'quiz' then raise exception 'Not a quiz' using errcode = '22023'; end if;
    if (select count(*) from public.learning_quiz_attempts where org_id = p_org_id and user_id = actor and lesson_id = l.id and created_at > now() - interval '1 day') >= 30 then
      raise exception 'Attempt limit' using errcode = 'P0001'; end if;
    answers := p_input->'answers';
    select count(*) into n_total from public.learning_quiz_questions where lesson_id = l.id;
    if n_total = 0 or jsonb_typeof(answers) is distinct from 'array' or jsonb_array_length(answers) <> n_total then raise exception 'Invalid answers' using errcode = '22023'; end if;
    -- Answers follow the order learning_command 'start' returned (sort, id). Non-integers count as wrong.
    select count(*) filter (where r.correct), jsonb_agg(jsonb_build_object('question_id', r.id, 'choice', r.choice, 'correct', r.correct) order by r.n),
      jsonb_agg(jsonb_build_object('question_id', r.id, 'correct', r.correct, 'correct_choice', r.correct_choice,
        'explanation_th', r.explanation_th, 'explanation_en', r.explanation_en) order by r.n)
      into n_correct, answers, results
    from (select q.id, q.n, q.correct_choice, q.explanation_th, q.explanation_en, answers->(q.n::integer - 1) as choice,
        answers->(q.n::integer - 1) = to_jsonb(q.correct_choice) as correct
      from (select x.*, row_number() over (order by x.sort, x.id) n from public.learning_quiz_questions x where x.lesson_id = l.id) q) r;
    pct := round(100.0 * n_correct / n_total);
    pass := pct >= 70;
    insert into public.learning_quiz_attempts(org_id, user_id, lesson_id, answers, correct, total, score, passed)
      values (p_org_id, actor, l.id, answers, n_correct, n_total, pct, pass);
    update public.learning_progress set best_score = greatest(coalesce(best_score, 0), pct), updated_at = now(),
      status = case when pass then 'completed' else status end, completed_at = case when pass then coalesce(completed_at, now()) else completed_at end
      where org_id = p_org_id and user_id = actor and lesson_id = l.id returning * into p;
    -- The answer key is revealed only for this submitted attempt, so the learner can learn from it.
    return jsonb_build_object('ok', true, 'score', pct, 'passed', pass, 'results', results, 'progress', to_jsonb(p) - 'org_id' - 'user_id');

  elsif op = 'check_practice' then
    if l.kind <> 'practice' then raise exception 'Not a practice step' using errcode = '22023'; end if;
    pass := private.learning_practice_done(p_org_id, actor, l.practice_check, p.started_at);
    update public.learning_progress set updated_at = now(),
      status = case when pass then 'completed' else status end, completed_at = case when pass then coalesce(completed_at, now()) else completed_at end
      where org_id = p_org_id and user_id = actor and lesson_id = l.id returning * into p;
    return jsonb_build_object('ok', true, 'passed', pass, 'progress', to_jsonb(p) - 'org_id' - 'user_id');

  elsif op = 'complete' then
    -- Quizzes and practice complete only through their own checks; a playable video needs 80% watched when its length is known.
    if l.kind not in ('video','interactive') or (l.kind = 'video' and trackable and l.duration_s is not null and p.video_position_s < l.duration_s * 0.8) then
      raise exception 'Lesson cannot be completed yet' using errcode = '55000'; end if;
    update public.learning_progress set status = 'completed', completed_at = coalesce(completed_at, now()), updated_at = now()
      where org_id = p_org_id and user_id = actor and lesson_id = l.id returning * into p;

  else raise exception 'Invalid operation' using errcode = '22023';
  end if;
  return jsonb_build_object('ok', true, 'progress', to_jsonb(p) - 'org_id' - 'user_id');
end;
$$;

-- The drive object behind a lesson video or course cover, for /learn/media. Members get files of published
-- lessons and courses; owners/admins also get their drafts. Null when the caller may not see it.
create function public.learning_media(p_org_id uuid, p_file_id uuid)
returns jsonb language plpgsql stable security definer set search_path = '' as $$
declare staff boolean;
begin
  if (select auth.uid()) is null or not private.is_org_member(p_org_id) then raise exception 'Workspace membership required' using errcode = '42501'; end if;
  staff := private.is_org_staff(p_org_id);
  if private.learning_live_file(p_org_id, p_file_id) is null or not (
    exists(select 1 from public.learning_lessons l join public.learning_courses c on c.id = l.course_id
      where l.drive_file_id = p_file_id and c.org_id = p_org_id and (staff or (l.published and c.published)))
    or exists(select 1 from public.learning_courses c where c.cover_drive_file_id = p_file_id and c.org_id = p_org_id and (staff or c.published))) then
    return null;
  end if;
  return (select jsonb_build_object('version_id', v.id, 'size_bytes', v.size_bytes, 'content_type', v.content_type, 'sha256', v.sha256)
    from public.drive_file_versions v where v.org_id = p_org_id and v.file_id = p_file_id order by v.version desc limit 1);
end;
$$;

-- Instructor view: the workspace's own courses in every state (with answer keys) and published platform
-- courses read-only, each with how far the workspace's active members got.
create function public.learning_manage_view(p_org_id uuid, p_course_id uuid default null)
returns jsonb language plpgsql stable security definer set search_path = '' as $$
declare members integer;
begin
  if (select auth.uid()) is null or not private.is_org_staff(p_org_id) then raise exception 'Administrator required' using errcode = '42501'; end if;
  select count(*) into members from public.memberships m where m.org_id = p_org_id and m.deactivated_at is null;
  if p_course_id is null then
    return jsonb_build_object('members', members, 'courses', coalesce((select jsonb_agg(jsonb_build_object(
        'id', c.id, 'platform', c.org_id is null, 'track', c.track, 'published', c.published, 'sort', c.sort,
        'title_th', c.title_th, 'title_en', c.title_en, 'summary_th', c.summary_th, 'summary_en', c.summary_en,
        'cover_url', c.cover_url, 'cover_drive_file_id', private.learning_live_file(c.org_id, c.cover_drive_file_id),
        'lesson_count', s.lesson_count, 'duration_s', s.duration_s, 'learners', s.learners, 'finished', s.finished
      ) order by c.org_id is null, c.sort, c.id)
      from public.learning_courses c
      cross join lateral (
        select (select count(*) from public.learning_lessons l where l.course_id = c.id and l.published) lesson_count,
          (select coalesce(sum(l.duration_s), 0) from public.learning_lessons l where l.course_id = c.id and l.published) duration_s,
          count(*) filter (where x.started > 0) learners,
          count(*) filter (where x.completed > 0 and x.completed = x.total) finished
        from (select m.user_id,
            count(p.lesson_id) started, count(p.lesson_id) filter (where p.status = 'completed') completed,
            (select count(*) from public.learning_lessons l where l.course_id = c.id and l.published) total
          from public.memberships m
          left join public.learning_progress p on p.org_id = p_org_id and p.user_id = m.user_id
            and p.lesson_id in (select l.id from public.learning_lessons l where l.course_id = c.id and l.published)
          where m.org_id = p_org_id and m.deactivated_at is null group by m.user_id) x) s
      where c.org_id = p_org_id or (c.org_id is null and c.published)), '[]'::jsonb));
  end if;
  return (select jsonb_build_object('members', members, 'course', jsonb_build_object(
      'id', c.id, 'platform', c.org_id is null, 'track', c.track, 'published', c.published, 'sort', c.sort,
      'title_th', c.title_th, 'title_en', c.title_en, 'summary_th', c.summary_th, 'summary_en', c.summary_en,
      'cover_url', c.cover_url, 'cover_drive_file_id', private.learning_live_file(c.org_id, c.cover_drive_file_id),
      'lessons', coalesce((select jsonb_agg(jsonb_build_object(
          'id', l.id, 'sort', l.sort, 'stage', l.stage, 'kind', l.kind, 'published', l.published,
          'title_th', l.title_th, 'title_en', l.title_en, 'body_th', l.body_th, 'body_en', l.body_en,
          'video_url', l.video_url, 'drive_file_id', private.learning_live_file(c.org_id, l.drive_file_id),
          'duration_s', l.duration_s, 'practice_check', l.practice_check,
          -- Platform answer keys stay with BBN; a workspace sees only its own.
          'questions', case when c.org_id is null then '[]'::jsonb else coalesce((select jsonb_agg(jsonb_build_object(
              'id', q.id, 'prompt_th', q.prompt_th, 'prompt_en', q.prompt_en, 'choices_th', q.choices_th, 'choices_en', q.choices_en,
              'correct_choice', q.correct_choice, 'explanation_th', q.explanation_th, 'explanation_en', q.explanation_en) order by q.sort, q.id)
            from public.learning_quiz_questions q where q.lesson_id = l.id), '[]'::jsonb) end,
          'question_count', (select count(*) from public.learning_quiz_questions q where q.lesson_id = l.id),
          'started', (select count(*) from public.learning_progress p join public.memberships m on m.org_id = p.org_id and m.user_id = p.user_id and m.deactivated_at is null
            where p.org_id = p_org_id and p.lesson_id = l.id),
          'completed', (select count(*) from public.learning_progress p join public.memberships m on m.org_id = p.org_id and m.user_id = p.user_id and m.deactivated_at is null
            where p.org_id = p_org_id and p.lesson_id = l.id and p.status = 'completed')
        ) order by l.sort, l.id) from public.learning_lessons l where l.course_id = c.id), '[]'::jsonb),
      'learners', coalesce((select jsonb_agg(jsonb_build_object('user_id', m.user_id, 'name', coalesce(nullif(pr.full_name, ''), ''),
          'started', x.started, 'completed', x.completed, 'avg_score', x.avg_score, 'last_activity_at', x.last_activity_at)
          order by x.completed desc, x.last_activity_at desc nulls last, m.user_id)
        from public.memberships m left join public.profiles pr on pr.id = m.user_id
        cross join lateral (select count(p.lesson_id) started, count(p.lesson_id) filter (where p.status = 'completed') completed,
            round(avg(p.best_score)) avg_score, max(p.updated_at) last_activity_at
          from public.learning_progress p join public.learning_lessons l on l.id = p.lesson_id and l.course_id = c.id and l.published
          where p.org_id = p_org_id and p.user_id = m.user_id) x
        where m.org_id = p_org_id and m.deactivated_at is null), '[]'::jsonb)))
    from public.learning_courses c where c.id = p_course_id and (c.org_id = p_org_id or (c.org_id is null and c.published)));
end;
$$;

-- Instructor commands. Only the workspace's own courses; table checks validate the fields.
create function public.learning_manage(p_org_id uuid, p_input jsonb)
returns jsonb language plpgsql volatile security definer set search_path = '' as $$
declare actor uuid := (select auth.uid()); op text := p_input->>'operation'; v_id uuid; v_course uuid; v_file uuid; v_cover uuid; q jsonb; i integer;
  uuid_re constant text := '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$';
begin
  if actor is null or not private.is_org_staff(p_org_id) then raise exception 'Administrator required' using errcode = '42501'; end if;
  if p_input is null or jsonb_typeof(p_input) <> 'object' or octet_length(p_input::text) > 131072 then raise exception 'Invalid input' using errcode = '22023'; end if;
  -- Every id the caller names must be a uuid; the course behind it must belong to this workspace.
  if coalesce(p_input->>'id', '') <> '' and p_input->>'id' !~ uuid_re or coalesce(p_input->>'course_id', '') <> '' and p_input->>'course_id' !~ uuid_re
    or coalesce(p_input->>'lesson_id', '') <> '' and p_input->>'lesson_id' !~ uuid_re then raise exception 'Invalid id' using errcode = '22023'; end if;
  if p_input ? 'lesson_id' then
    select l.course_id into v_course from public.learning_lessons l join public.learning_courses c on c.id = l.course_id
      where l.id = (p_input->>'lesson_id')::uuid and c.org_id = p_org_id;
    if v_course is null then raise exception 'Lesson not found' using errcode = '22023'; end if;
  elsif nullif(p_input->>'course_id', '') is not null then
    select c.id into v_course from public.learning_courses c where c.id = (p_input->>'course_id')::uuid and c.org_id = p_org_id;
    if v_course is null then raise exception 'Course not found' using errcode = '22023'; end if;
  end if;

  if op = 'save_course' then
    v_cover := nullif(p_input->>'cover_drive_file_id', '')::uuid;
    if v_cover is not null and not private.learning_linkable_file(p_org_id, v_cover, 'image/') then raise exception 'Invalid cover' using errcode = '22023'; end if;
    if v_course is null then
      insert into public.learning_courses(org_id, track, title_th, title_en, summary_th, summary_en, cover_url, cover_drive_file_id, published, sort)
        values (p_org_id, p_input->>'track', p_input->>'title_th', p_input->>'title_en', coalesce(p_input->>'summary_th', ''), coalesce(p_input->>'summary_en', ''),
          nullif(p_input->>'cover_url', ''), v_cover, coalesce((p_input->>'published')::boolean, false),
          coalesce((select max(sort) + 1 from public.learning_courses where org_id = p_org_id), 1))
        returning id into v_id;
    else
      update public.learning_courses set track = p_input->>'track', title_th = p_input->>'title_th', title_en = p_input->>'title_en',
          summary_th = coalesce(p_input->>'summary_th', ''), summary_en = coalesce(p_input->>'summary_en', ''),
          cover_url = nullif(p_input->>'cover_url', ''), cover_drive_file_id = v_cover,
          published = coalesce((p_input->>'published')::boolean, published), updated_at = now()
        where id = v_course returning id into v_id;
    end if;

  elsif op = 'publish_course' then
    if v_course is null or jsonb_typeof(p_input->'published') is distinct from 'boolean' then raise exception 'Invalid input' using errcode = '22023'; end if;
    update public.learning_courses set published = (p_input->>'published')::boolean, updated_at = now() where id = v_course returning id into v_id;

  elsif op = 'delete_course' then
    if v_course is null then raise exception 'Invalid input' using errcode = '22023'; end if;
    -- Learner history keeps its lessons (no cascade): such a course fails here with 23503 and is unpublished instead.
    delete from public.learning_courses where id = v_course returning id into v_id;

  elsif op = 'reorder_courses' then
    if jsonb_typeof(p_input->'course_ids') is distinct from 'array' or jsonb_array_length(p_input->'course_ids') > 500
      or exists(select 1 from jsonb_array_elements_text(p_input->'course_ids') e where e !~ uuid_re) then raise exception 'Invalid input' using errcode = '22023'; end if;
    update public.learning_courses c set sort = e.n, updated_at = now()
      from jsonb_array_elements_text(p_input->'course_ids') with ordinality e(id, n) where c.id = e.id::uuid and c.org_id = p_org_id;

  elsif op = 'save_lesson' then
    if v_course is null then raise exception 'Invalid input' using errcode = '22023'; end if;
    v_file := nullif(p_input->>'drive_file_id', '')::uuid;
    if v_file is not null and not private.learning_linkable_file(p_org_id, v_file, 'video/') then raise exception 'Invalid video' using errcode = '22023'; end if;
    if p_input ? 'lesson_id' then
      -- Quiz scores and practice checks belong to their type; only article and video lessons may switch.
      if exists(select 1 from public.learning_lessons where id = (p_input->>'lesson_id')::uuid and kind <> p_input->>'kind'
          and (kind in ('quiz','practice') or p_input->>'kind' in ('quiz','practice'))) then raise exception 'Lesson type is fixed' using errcode = '22023'; end if;
      update public.learning_lessons set stage = p_input->>'stage', kind = p_input->>'kind', title_th = p_input->>'title_th', title_en = p_input->>'title_en',
          body_th = coalesce(p_input->>'body_th', ''), body_en = coalesce(p_input->>'body_en', ''), video_url = nullif(p_input->>'video_url', ''),
          drive_file_id = v_file, duration_s = nullif(p_input->>'duration_s', '')::integer, practice_check = nullif(p_input->>'practice_check', ''),
          published = coalesce((p_input->>'published')::boolean, published), updated_at = now()
        where id = (p_input->>'lesson_id')::uuid returning id into v_id;
    else
      insert into public.learning_lessons(course_id, sort, stage, kind, title_th, title_en, body_th, body_en, video_url, drive_file_id, duration_s, practice_check, published)
        values (v_course, coalesce((select max(sort) + 1 from public.learning_lessons where course_id = v_course), 1), p_input->>'stage', p_input->>'kind',
          p_input->>'title_th', p_input->>'title_en', coalesce(p_input->>'body_th', ''), coalesce(p_input->>'body_en', ''), nullif(p_input->>'video_url', ''),
          v_file, nullif(p_input->>'duration_s', '')::integer, nullif(p_input->>'practice_check', ''), coalesce((p_input->>'published')::boolean, true))
        returning id into v_id;
    end if;
    update public.learning_courses set updated_at = now() where id = v_course;

  elsif op = 'delete_lesson' then
    if not p_input ? 'lesson_id' then raise exception 'Invalid input' using errcode = '22023'; end if;
    delete from public.learning_lessons where id = (p_input->>'lesson_id')::uuid returning id into v_id;

  elsif op = 'reorder_lessons' then
    if v_course is null or jsonb_typeof(p_input->'lesson_ids') is distinct from 'array' or jsonb_array_length(p_input->'lesson_ids') > 500
      or exists(select 1 from jsonb_array_elements_text(p_input->'lesson_ids') e where e !~ uuid_re) then raise exception 'Invalid input' using errcode = '22023'; end if;
    update public.learning_lessons l set sort = e.n, updated_at = now()
      from jsonb_array_elements_text(p_input->'lesson_ids') with ordinality e(id, n) where l.id = e.id::uuid and l.course_id = v_course;
    v_id := v_course;

  elsif op = 'save_quiz' then
    -- Replaces the lesson's questions. Past attempts keep their own copy of answers and scores.
    if not p_input ? 'lesson_id' or jsonb_typeof(p_input->'questions') is distinct from 'array' or jsonb_array_length(p_input->'questions') > 50 then
      raise exception 'Invalid input' using errcode = '22023'; end if;
    if (select kind from public.learning_lessons where id = (p_input->>'lesson_id')::uuid) <> 'quiz' then raise exception 'Not a quiz' using errcode = '22023'; end if;
    delete from public.learning_quiz_questions where lesson_id = (p_input->>'lesson_id')::uuid;
    i := 0;
    for q in select * from jsonb_array_elements(p_input->'questions') loop
      i := i + 1;
      if jsonb_typeof(q->'choices_th') is distinct from 'array' or jsonb_typeof(q->'choices_en') is distinct from 'array'
        or jsonb_typeof(q->'correct_choice') is distinct from 'number' then raise exception 'Invalid question' using errcode = '22023'; end if;
      insert into public.learning_quiz_questions(lesson_id, sort, prompt_th, prompt_en, choices_th, choices_en, correct_choice, explanation_th, explanation_en)
        values ((p_input->>'lesson_id')::uuid, i, q->>'prompt_th', q->>'prompt_en',
          array(select jsonb_array_elements_text(q->'choices_th')), array(select jsonb_array_elements_text(q->'choices_en')),
          (q->>'correct_choice')::integer, coalesce(q->>'explanation_th', ''), coalesce(q->>'explanation_en', ''));
    end loop;
    v_id := (p_input->>'lesson_id')::uuid;

  else raise exception 'Invalid operation' using errcode = '22023';
  end if;
  return jsonb_build_object('ok', true, 'id', v_id);
end;
$$;

revoke all on function private.learning_linkable_file(uuid,uuid,text), private.learning_live_file(uuid,uuid) from public,anon,authenticated,service_role;
revoke all on function public.learning_media(uuid,uuid), public.learning_manage_view(uuid,uuid), public.learning_manage(uuid,jsonb) from public,anon,service_role;
grant execute on function public.learning_media(uuid,uuid), public.learning_manage_view(uuid,uuid), public.learning_manage(uuid,jsonb) to authenticated;
comment on function public.learning_media(uuid,uuid) is 'Drive object behind a visible lesson video or course cover; null otherwise.';
comment on function public.learning_manage_view(uuid,uuid) is 'Owner/admin: own courses in every state with answer keys, platform courses read-only, member completion.';
comment on function public.learning_manage(uuid,jsonb) is 'Owner/admin: save/publish/delete/reorder own courses and lessons, replace quiz questions.';
