-- Learn v3 security review fixes.
--  * learning_media re-checks at read time what learning_linkable_file checked at attach time: the latest
--    version is still a video (lesson) or an image (cover), and the file is not in a sensitive folder.
--  * learning_command: input up to 64 KB; every answer is checked against its question type before storing.
--  * review_attempt: an instructor never grades their own attempt.

create or replace function public.learning_media(p_org_id uuid, p_file_id uuid)
returns jsonb language plpgsql stable security definer set search_path = '' as $$
declare staff boolean; v public.drive_file_versions;
begin
  if (select auth.uid()) is null or not private.is_org_member(p_org_id) then raise exception 'Workspace membership required' using errcode = '42501'; end if;
  staff := private.is_org_staff(p_org_id);
  select * into v from public.drive_file_versions where org_id = p_org_id and file_id = p_file_id order by version desc limit 1;
  if v.id is null or private.learning_live_file(p_org_id, p_file_id) is null
    or exists(select 1 from public.drive_files f where f.org_id = p_org_id and f.id = p_file_id and f.folder_id is not null
      and private.drive_sensitive_folder(p_org_id, f.folder_id) is not null)
    or not (
      (v.content_type like 'video/%' and exists(select 1 from public.learning_lessons l join public.learning_courses c on c.id = l.course_id
        where l.drive_file_id = p_file_id and c.org_id = p_org_id and (staff or (l.published and c.published))))
      or (v.content_type like 'image/%' and exists(select 1 from public.learning_courses c
        where c.cover_drive_file_id = p_file_id and c.org_id = p_org_id and (staff or c.published)))) then
    return null;
  end if;
  return jsonb_build_object('version_id', v.id, 'size_bytes', v.size_bytes, 'content_type', v.content_type, 'sha256', v.sha256);
end;
$$;

create or replace function public.learning_command(p_org_id uuid, p_input jsonb)
returns jsonb language plpgsql volatile security definer set search_path = '' as $$
declare actor uuid := (select auth.uid()); op text := p_input->>'operation'; l public.learning_lessons;
  p public.learning_progress; answers jsonb; results jsonb; n_correct integer; n_total integer; pct integer; pass boolean;
  pos integer; has_video boolean; trackable boolean; course_org uuid; written boolean;
begin
  if actor is null or not private.is_org_member(p_org_id) then raise exception 'Workspace membership required' using errcode = '42501'; end if;
  if p_input is null or jsonb_typeof(p_input) <> 'object' or octet_length(p_input::text) > 65536 then raise exception 'Invalid input' using errcode = '22023'; end if;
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
      'questions', case when l.kind = 'quiz' then coalesce((select jsonb_agg(jsonb_build_object('id', q.id, 'type', q.qtype, 'prompt_th', q.prompt_th, 'prompt_en', q.prompt_en,
        'choices_th', q.choices_th, 'choices_en', q.choices_en) order by q.sort, q.id) from public.learning_quiz_questions q where q.lesson_id = l.id), '[]'::jsonb) end,
      -- The learner's latest attempt with written answers: waiting, or the instructor's score and feedback.
      'review', case when l.kind = 'quiz' then (select jsonb_build_object('status', a.status, 'score', a.score, 'passed', a.passed, 'created_at', a.created_at, 'reviewed_at', a.reviewed_at,
          'items', (select jsonb_agg(jsonb_build_object('question_id', x->>'question_id', 'prompt_th', x->>'prompt_th', 'prompt_en', x->>'prompt_en', 'answer', x->>'choice',
              'score', (select r->'score' from jsonb_array_elements(coalesce(a.review, '[]')) r where r->>'question_id' = x->>'question_id' limit 1),
              'feedback', (select r->>'feedback' from jsonb_array_elements(coalesce(a.review, '[]')) r where r->>'question_id' = x->>'question_id' limit 1)))
            from jsonb_array_elements(a.answers) x where x->>'type' = 'long'))
        from public.learning_quiz_attempts a where a.org_id = p_org_id and a.user_id = actor and a.lesson_id = l.id
          and exists(select 1 from jsonb_array_elements(a.answers) x where x->>'type' = 'long')
        order by a.created_at desc limit 1) end);

  elsif op = 'video_progress' then
    if not has_video or jsonb_typeof(p_input->'position_s') is distinct from 'number' or (p_input->>'position_s') !~ '^[0-9]{1,5}$' then
      raise exception 'Invalid position' using errcode = '22023'; end if;
    pos := least((p_input->>'position_s')::integer, coalesce(l.duration_s, 86400));
    update public.learning_progress set video_position_s = greatest(video_position_s, pos), updated_at = now()
      where org_id = p_org_id and user_id = actor and lesson_id = l.id returning * into p;

  elsif op = 'submit_quiz' then
    if l.kind <> 'quiz' then raise exception 'Not a quiz' using errcode = '22023'; end if;
    -- One attempt at a time waits for the instructor.
    if exists(select 1 from public.learning_quiz_attempts where org_id = p_org_id and user_id = actor and lesson_id = l.id and status = 'pending') then
      raise exception 'Waiting for review' using errcode = '55000'; end if;
    if (select count(*) from public.learning_quiz_attempts where org_id = p_org_id and user_id = actor and lesson_id = l.id and created_at > now() - interval '1 day') >= 30 then
      raise exception 'Attempt limit' using errcode = 'P0001'; end if;
    answers := p_input->'answers';
    select count(*) into n_total from public.learning_quiz_questions where lesson_id = l.id;
    if n_total = 0 or jsonb_typeof(answers) is distinct from 'array' or jsonb_array_length(answers) <> n_total then raise exception 'Invalid answers' using errcode = '22023'; end if;
    -- Answers follow the order learning_command 'start' returned (sort, id): a choice index, an array of
    -- indexes, or text. Anything else counts as wrong; a written answer must be text up to 5000 characters.
    -- Every answer must have its question's shape before anything is stored: a choice index in range, distinct
    -- indexes in range (no more than there are choices), short text up to 500 and written text up to 5000 characters.
    if exists(select 1 from (select x.qtype, cardinality(x.choices_th) k, answers->(row_number() over (order by x.sort, x.id)::integer - 1) a
          from public.learning_quiz_questions x where x.lesson_id = l.id) q
        where case q.qtype
          when 'single' then jsonb_typeof(q.a) is distinct from 'number' or (q.a #>> '{}') !~ '^[0-9]{1,2}$' or (q.a #>> '{}')::integer >= q.k
          when 'multi' then jsonb_typeof(q.a) is distinct from 'array' or jsonb_array_length(q.a) > q.k
            or exists(select 1 from jsonb_array_elements(q.a) e where jsonb_typeof(e) <> 'number' or (e #>> '{}') !~ '^[0-9]{1,2}$' or (e #>> '{}')::integer >= q.k)
            or (select count(distinct e #>> '{}') from jsonb_array_elements(q.a) e) <> jsonb_array_length(q.a)
          when 'short' then jsonb_typeof(q.a) is distinct from 'string' or length(q.a #>> '{}') > 500
          else jsonb_typeof(q.a) is distinct from 'string' or length(q.a #>> '{}') > 5000 end) then
      raise exception 'Invalid answers' using errcode = '22023'; end if;
    select count(*) filter (where r.correct), bool_or(r.qtype = 'long'),
      jsonb_agg(jsonb_build_object('question_id', r.id, 'type', r.qtype, 'choice', r.choice, 'correct', r.correct)
        || case when r.qtype = 'long' then jsonb_build_object('prompt_th', r.prompt_th, 'prompt_en', r.prompt_en) else '{}' end order by r.n),
      jsonb_agg(jsonb_build_object('question_id', r.id, 'type', r.qtype, 'correct', r.correct, 'correct_choice', r.correct_choice, 'correct_choices', r.correct_choices,
        'accepted_answers', r.accepted_answers, 'explanation_th', r.explanation_th, 'explanation_en', r.explanation_en) order by r.n)
      into n_correct, written, answers, results
    from (select q.id, q.n, q.qtype, q.prompt_th, q.prompt_en, q.correct_choice, q.correct_choices, q.accepted_answers, q.explanation_th, q.explanation_en,
        answers->(q.n::integer - 1) as choice, private.learning_grade(q.qrow, answers->(q.n::integer - 1)) as correct
      from (select x.*, x as qrow, row_number() over (order by x.sort, x.id) n from public.learning_quiz_questions x where x.lesson_id = l.id) q) r;
    if written then
      insert into public.learning_quiz_attempts(org_id, user_id, lesson_id, answers, correct, total, status)
        values (p_org_id, actor, l.id, answers, n_correct, n_total, 'pending');
      update public.learning_progress set updated_at = now() where org_id = p_org_id and user_id = actor and lesson_id = l.id returning * into p;
      return jsonb_build_object('ok', true, 'pending', true, 'results', results, 'progress', to_jsonb(p) - 'org_id' - 'user_id');
    end if;
    pct := round(100.0 * n_correct / n_total);
    pass := pct >= l.pass_mark;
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

create or replace function public.learning_manage(p_org_id uuid, p_input jsonb)
returns jsonb language plpgsql volatile security definer set search_path = '' as $$
declare actor uuid := (select auth.uid()); op text := p_input->>'operation'; v_id uuid; v_course uuid; v_file uuid; v_cover uuid;
  att public.learning_quiz_attempts; pct integer; mark integer; items jsonb := p_input->'items';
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
          pass_mark = coalesce(nullif(p_input->>'pass_mark', '')::integer, pass_mark),
          published = coalesce((p_input->>'published')::boolean, published), updated_at = now()
        where id = (p_input->>'lesson_id')::uuid returning id into v_id;
    else
      insert into public.learning_lessons(course_id, sort, stage, kind, title_th, title_en, body_th, body_en, video_url, drive_file_id, duration_s, practice_check, pass_mark, published)
        values (v_course, coalesce((select max(sort) + 1 from public.learning_lessons where course_id = v_course), 1), p_input->>'stage', p_input->>'kind',
          p_input->>'title_th', p_input->>'title_en', coalesce(p_input->>'body_th', ''), coalesce(p_input->>'body_en', ''), nullif(p_input->>'video_url', ''),
          v_file, nullif(p_input->>'duration_s', '')::integer, nullif(p_input->>'practice_check', ''), coalesce(nullif(p_input->>'pass_mark', '')::integer, 70),
          coalesce((p_input->>'published')::boolean, true))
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
    if not p_input ? 'lesson_id' then raise exception 'Invalid input' using errcode = '22023'; end if;
    if (select kind from public.learning_lessons where id = (p_input->>'lesson_id')::uuid) <> 'quiz' then raise exception 'Not a quiz' using errcode = '22023'; end if;
    perform private.learning_put_questions((p_input->>'lesson_id')::uuid, p_input->'questions');
    v_id := (p_input->>'lesson_id')::uuid;

  elsif op = 'review_attempt' then
    -- Grades every written answer of one waiting attempt in this workspace (own or platform course); never one's own.
    if coalesce(p_input->>'attempt_id', '') !~ uuid_re or jsonb_typeof(items) is distinct from 'array' then raise exception 'Invalid input' using errcode = '22023'; end if;
    select * into att from public.learning_quiz_attempts where id = (p_input->>'attempt_id')::uuid and org_id = p_org_id and status = 'pending' and user_id <> actor for update;
    if att.id is null then raise exception 'Attempt not found' using errcode = '22023'; end if;
    if jsonb_array_length(items) <> (select count(*) from jsonb_array_elements(att.answers) x where x->>'type' = 'long')
      or jsonb_array_length(items) <> (select count(distinct r->>'question_id') from jsonb_array_elements(items) r)
      or exists(select 1 from jsonb_array_elements(items) r where jsonb_typeof(r) <> 'object' or jsonb_typeof(r->'score') is distinct from 'number'
        or (r->>'score') !~ '^[0-9]{1,3}$' or (r->>'score')::integer > 100 or length(coalesce(r->>'feedback', '')) > 2000
        or not exists(select 1 from jsonb_array_elements(att.answers) x where x->>'type' = 'long' and x->>'question_id' = r->>'question_id'))
    then raise exception 'Invalid review' using errcode = '22023'; end if;
    -- Each question is worth the same: auto-graded ones 0 or 1, a written one its score / 100.
    pct := round(100.0 * (att.correct + (select sum((r->>'score')::integer) from jsonb_array_elements(items) r) / 100.0) / att.total);
    select pass_mark into mark from public.learning_lessons where id = att.lesson_id;
    update public.learning_quiz_attempts set status = 'graded', score = pct, passed = pct >= mark, reviewed_by = actor, reviewed_at = now(),
        review = (select jsonb_agg(jsonb_build_object('question_id', r->>'question_id', 'score', (r->>'score')::integer, 'feedback', coalesce(btrim(r->>'feedback'), ''))) from jsonb_array_elements(items) r)
      where id = att.id;
    update public.learning_progress set best_score = greatest(coalesce(best_score, 0), pct), updated_at = now(),
        status = case when pct >= mark then 'completed' else status end, completed_at = case when pct >= mark then coalesce(completed_at, now()) else completed_at end
      where org_id = p_org_id and user_id = att.user_id and lesson_id = att.lesson_id;
    v_id := att.id;

  else raise exception 'Invalid operation' using errcode = '22023';
  end if;
  return jsonb_build_object('ok', true, 'id', v_id);
end;
$$;
