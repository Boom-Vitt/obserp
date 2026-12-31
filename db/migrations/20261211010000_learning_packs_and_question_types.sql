-- Learn v3: course packs and more question types.
--  * A course pack (JSON) carries one course with its lessons and answer keys between installs. Workspace
--    instructors export their own courses; the machine operator imports a pack as a platform course
--    (org_id null), replacing the earlier version of the same pack id. BBN's starter courses ship as packs
--    (content/learning/*.json) through private.learning_import_pack, the same path the operator uses.
--  * Questions: single choice, multiple select, short typed answer (graded in SQL against accepted answers)
--    and long written answer (graded by a workspace instructor). Pass mark per lesson (default 70%).
-- Tables stay server-only; answer keys still never reach learners before they submit.

-- Courses: pack identity on platform courses; a pack may carry its cover inline (data:image) because
-- the drive is per install.
alter table public.learning_courses
  add column pack_id text check (pack_id ~ '^[a-z0-9][a-z0-9._-]{1,79}$'),
  add column pack_version bigint check (pack_version >= 1),
  add constraint learning_courses_pack_platform check ((pack_id is null or org_id is null) and ((pack_id is null) = (pack_version is null)));
create unique index learning_courses_pack on public.learning_courses(pack_id) where org_id is null;
alter table public.learning_courses drop constraint learning_courses_cover_url_check;
alter table public.learning_courses add constraint learning_courses_cover_url_check check (
  (cover_url ~ '^https://' and length(cover_url) <= 2000)
  or (org_id is null and length(cover_url) <= 1400000 and cover_url ~ '^data:image/(png|jpeg|webp);base64,[A-Za-z0-9+/]+={0,2}$'));

alter table public.learning_lessons add column pass_mark integer not null default 70 check (pass_mark between 1 and 100);

-- Questions by type. Choices only for single/multi; one key column per type.
alter table public.learning_quiz_questions
  add column qtype text not null default 'single' check (qtype in ('single','multi','short','long')),
  add column correct_choices integer[],
  add column accepted_answers text[],
  alter column correct_choice drop not null;
alter table public.learning_quiz_questions
  drop constraint learning_quiz_questions_check1,
  drop constraint learning_quiz_questions_choices_th_check,
  drop constraint learning_quiz_questions_choices_en_check,
  add constraint learning_quiz_questions_choices_check check (array_position(choices_th, null) is null and array_position(choices_en, null) is null and
    case when qtype in ('single','multi') then cardinality(choices_th) between 2 and 6 else cardinality(choices_th) = 0 end),
  add constraint learning_quiz_questions_single_key check ((qtype = 'single') = (correct_choice is not null) and (correct_choice is null or (correct_choice >= 0 and correct_choice < cardinality(choices_th)))),
  add constraint learning_quiz_questions_multi_key check ((qtype = 'multi') = (correct_choices is not null) and (correct_choices is null or
    (cardinality(correct_choices) >= 1 and array_position(correct_choices, null) is null and 0 <= all(correct_choices) and cardinality(choices_th) > all(correct_choices)))),
  add constraint learning_quiz_questions_short_key check ((qtype = 'short') = (accepted_answers is not null) and (accepted_answers is null or
    (cardinality(accepted_answers) between 1 and 20 and array_position(accepted_answers, null) is null)));

-- Attempts with a written answer wait for an instructor: no score until reviewed. The review (score and
-- feedback per written answer) is the only update an attempt ever gets.
alter table public.learning_quiz_attempts
  add column status text not null default 'graded' check (status in ('graded','pending')),
  add column review jsonb check (jsonb_typeof(review) = 'array'),
  add column reviewed_by uuid references auth.users(id) on delete set null,
  add column reviewed_at timestamptz,
  alter column score drop not null,
  alter column passed drop not null,
  add constraint learning_quiz_attempts_pending check ((status = 'pending') = (score is null) and (score is null) = (passed is null));
create index learning_quiz_attempts_pending on public.learning_quiz_attempts(org_id, created_at) where status = 'pending';
create index learning_quiz_attempts_reviewer on public.learning_quiz_attempts(reviewed_by);
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('learning_quiz_attempts','review','personal','unverified',false),
  ('learning_quiz_attempts','reviewed_by','personal','unverified',false);

-- Typed answers compare case-insensitively, ignoring spaces (also zero-width) and with Thai digits as Arabic.
create function private.learning_norm(p text)
returns text language sql immutable set search_path = '' as $$
  select regexp_replace(translate(lower(normalize(coalesce(p, ''), NFC)), '๐๑๒๓๔๕๖๗๘๙', '0123456789'), '[\s​]+', '', 'g');
$$;

-- True/false for auto-graded questions; null for a written answer (an instructor grades it).
create function private.learning_grade(q public.learning_quiz_questions, a jsonb)
returns boolean language sql immutable set search_path = '' as $$
  select case q.qtype
    when 'single' then coalesce(a = to_jsonb(q.correct_choice), false)
    when 'multi' then coalesce(jsonb_typeof(a) = 'array' and jsonb_array_length(a) between 1 and 6
      and not exists(select 1 from jsonb_array_elements(a) e where jsonb_typeof(e) <> 'number')
      and (select array_agg(distinct e::text order by e::text) from jsonb_array_elements(a) e)
        = (select array_agg(distinct c::text order by c::text) from unnest(q.correct_choices) c), false)
    when 'short' then coalesce(jsonb_typeof(a) = 'string' and private.learning_norm(a #>> '{}') <> ''
      and private.learning_norm(a #>> '{}') in (select private.learning_norm(x) from unnest(q.accepted_answers) x), false)
    end;
$$;

-- Replaces a lesson's questions (instructor quiz editor and pack import). Past attempts keep their own copies.
create function private.learning_put_questions(p_lesson uuid, p_questions jsonb)
returns void language plpgsql security definer set search_path = '' as $$
declare q jsonb; i integer := 0; t text;
begin
  if jsonb_typeof(p_questions) is distinct from 'array' or jsonb_array_length(p_questions) > 50 then raise exception 'Invalid questions' using errcode = '22023'; end if;
  delete from public.learning_quiz_questions where lesson_id = p_lesson;
  for q in select * from jsonb_array_elements(p_questions) loop
    i := i + 1;
    t := coalesce(q->>'type', 'single');
    if jsonb_typeof(q) <> 'object' or t not in ('single','multi','short','long')
      or t in ('single','multi') and (jsonb_typeof(q->'choices_th') is distinct from 'array' or jsonb_typeof(q->'choices_en') is distinct from 'array')
      or t = 'single' and jsonb_typeof(q->'correct_choice') is distinct from 'number'
      or t = 'multi' and (jsonb_typeof(q->'correct_choices') is distinct from 'array' or exists(select 1 from jsonb_array_elements(q->'correct_choices') e where jsonb_typeof(e) <> 'number'))
      or t = 'short' and (jsonb_typeof(q->'accepted_answers') is distinct from 'array' or exists(select 1 from jsonb_array_elements(q->'accepted_answers') e where jsonb_typeof(e) <> 'string' or btrim(e #>> '{}') = ''))
    then raise exception 'Invalid question' using errcode = '22023'; end if;
    insert into public.learning_quiz_questions(lesson_id, sort, qtype, prompt_th, prompt_en, choices_th, choices_en, correct_choice, correct_choices, accepted_answers, explanation_th, explanation_en)
      values (p_lesson, i, t, q->>'prompt_th', q->>'prompt_en',
        case when t in ('single','multi') then array(select jsonb_array_elements_text(q->'choices_th')) else '{}' end,
        case when t in ('single','multi') then array(select jsonb_array_elements_text(q->'choices_en')) else '{}' end,
        case when t = 'single' then (q->>'correct_choice')::integer end,
        case when t = 'multi' then array(select distinct e::integer from jsonb_array_elements_text(q->'correct_choices') e order by 1) end,
        case when t = 'short' then array(select btrim(e) from jsonb_array_elements_text(q->'accepted_answers') e) end,
        coalesce(q->>'explanation_th', ''), coalesce(q->>'explanation_en', ''));
  end loop;
end;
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
          'duration_s', l.duration_s, 'practice_check', l.practice_check, 'pass_mark', l.pass_mark,
          'question_count', (select count(*) from public.learning_quiz_questions q where q.lesson_id = l.id),
          'progress', (select jsonb_build_object('status', p.status, 'video_position_s', p.video_position_s, 'best_score', p.best_score,
              'started_at', p.started_at, 'updated_at', p.updated_at, 'completed_at', p.completed_at)
            from public.learning_progress p where p.org_id = p_org_id and p.user_id = actor and p.lesson_id = l.id)
        ) order by l.sort, l.id) from public.learning_lessons l where l.course_id = c.id and l.published), '[]'::jsonb)
    ) order by c.org_id is not null, c.sort, c.id)
    from public.learning_courses c where c.published and (c.org_id is null or c.org_id = p_org_id)), '[]'::jsonb));
end;
$$;

-- v3: question types, pass mark per lesson, and written answers that wait for an instructor.
create or replace function public.learning_command(p_org_id uuid, p_input jsonb)
returns jsonb language plpgsql volatile security definer set search_path = '' as $$
declare actor uuid := (select auth.uid()); op text := p_input->>'operation'; l public.learning_lessons;
  p public.learning_progress; answers jsonb; results jsonb; n_correct integer; n_total integer; pct integer; pass boolean;
  pos integer; has_video boolean; trackable boolean; course_org uuid; written boolean;
begin
  if actor is null or not private.is_org_member(p_org_id) then raise exception 'Workspace membership required' using errcode = '42501'; end if;
  if p_input is null or jsonb_typeof(p_input) <> 'object' or octet_length(p_input::text) > 262144 then raise exception 'Invalid input' using errcode = '22023'; end if;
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
    if exists(select 1 from (select x.qtype, row_number() over (order by x.sort, x.id) n from public.learning_quiz_questions x where x.lesson_id = l.id) q
        where q.qtype = 'long' and (jsonb_typeof(answers->(q.n::integer - 1)) is distinct from 'string' or length(answers->>(q.n::integer - 1)) > 5000)) then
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

-- Instructor view, v3: question keys of every type, pass marks, pack identity, and the review queue
-- (attempts in this workspace waiting for a written-answer grade, platform courses included).
create or replace function public.learning_manage_view(p_org_id uuid, p_course_id uuid default null)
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
        'pack_id', c.pack_id, 'pack_version', c.pack_version,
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
      where c.org_id = p_org_id or (c.org_id is null and c.published)), '[]'::jsonb),
      'reviews', coalesce((select jsonb_agg(jsonb_build_object('attempt_id', a.id, 'name', coalesce(pr.full_name, ''), 'created_at', a.created_at,
          'course_id', c.id, 'course_th', c.title_th, 'course_en', c.title_en, 'lesson_th', l.title_th, 'lesson_en', l.title_en,
          'correct', a.correct, 'total', a.total, 'pass_mark', l.pass_mark,
          'items', (select jsonb_agg(jsonb_build_object('question_id', x->>'question_id', 'prompt_th', x->>'prompt_th', 'prompt_en', x->>'prompt_en', 'answer', x->>'choice',
              'guide_th', q.explanation_th, 'guide_en', q.explanation_en))
            from jsonb_array_elements(a.answers) x left join public.learning_quiz_questions q on q.id::text = x->>'question_id' where x->>'type' = 'long')
        ) order by a.created_at)
        from (select * from public.learning_quiz_attempts where org_id = p_org_id and status = 'pending' order by created_at limit 100) a
        join public.learning_lessons l on l.id = a.lesson_id join public.learning_courses c on c.id = l.course_id
        left join public.profiles pr on pr.id = a.user_id), '[]'::jsonb));
  end if;
  return (select jsonb_build_object('members', members, 'course', jsonb_build_object(
      'id', c.id, 'platform', c.org_id is null, 'track', c.track, 'published', c.published, 'sort', c.sort,
      'title_th', c.title_th, 'title_en', c.title_en, 'summary_th', c.summary_th, 'summary_en', c.summary_en,
      'cover_url', c.cover_url, 'cover_drive_file_id', private.learning_live_file(c.org_id, c.cover_drive_file_id),
      'pack_id', c.pack_id, 'pack_version', c.pack_version,
      'lessons', coalesce((select jsonb_agg(jsonb_build_object(
          'id', l.id, 'sort', l.sort, 'stage', l.stage, 'kind', l.kind, 'published', l.published, 'pass_mark', l.pass_mark,
          'title_th', l.title_th, 'title_en', l.title_en, 'body_th', l.body_th, 'body_en', l.body_en,
          'video_url', l.video_url, 'drive_file_id', private.learning_live_file(c.org_id, l.drive_file_id),
          'duration_s', l.duration_s, 'practice_check', l.practice_check,
          -- Platform answer keys stay with BBN; a workspace sees only its own.
          'questions', case when c.org_id is null then '[]'::jsonb else coalesce((select jsonb_agg(jsonb_build_object(
              'id', q.id, 'type', q.qtype, 'prompt_th', q.prompt_th, 'prompt_en', q.prompt_en, 'choices_th', q.choices_th, 'choices_en', q.choices_en,
              'correct_choice', q.correct_choice, 'correct_choices', q.correct_choices, 'accepted_answers', q.accepted_answers,
              'explanation_th', q.explanation_th, 'explanation_en', q.explanation_en) order by q.sort, q.id)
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

-- Instructor commands, v3: pass mark on lessons, typed questions, and review_attempt (grade written answers).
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
    -- Grades every written answer of one waiting attempt in this workspace (own or platform course).
    if coalesce(p_input->>'attempt_id', '') !~ uuid_re or jsonb_typeof(items) is distinct from 'array' then raise exception 'Invalid input' using errcode = '22023'; end if;
    select * into att from public.learning_quiz_attempts where id = (p_input->>'attempt_id')::uuid and org_id = p_org_id and status = 'pending' for update;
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

-- A workspace course as a course pack. Ids are derived from the pack id so a pack never collides with
-- the course it was exported from (BBN may import its own pack on the authoring machine). Drive videos
-- stay on this machine: such lessons are listed so the instructor can add a hosted link first.
create function public.learning_export_pack(p_org_id uuid, p_course_id uuid, p_pack_id text)
returns jsonb language plpgsql stable security definer set search_path = '' as $$
declare c public.learning_courses;
begin
  if (select auth.uid()) is null or not private.is_org_staff(p_org_id) then raise exception 'Administrator required' using errcode = '42501'; end if;
  if coalesce(p_pack_id, '') !~ '^[a-z0-9][a-z0-9._-]{1,79}$' then raise exception 'Invalid pack id' using errcode = '22023'; end if;
  select * into c from public.learning_courses where id = p_course_id and org_id = p_org_id;
  if c.id is null then return null; end if;
  return jsonb_build_object(
    'cover_drive_file_id', private.learning_live_file(c.org_id, c.cover_drive_file_id),
    'drive_only', coalesce((select jsonb_agg(jsonb_build_object('title_th', l.title_th, 'title_en', l.title_en) order by l.sort, l.id)
      from public.learning_lessons l where l.course_id = c.id and l.video_url is null and private.learning_live_file(c.org_id, l.drive_file_id) is not null), '[]'::jsonb),
    'pack', jsonb_build_object('format', 'obserp.learning-pack', 'format_version', 1, 'pack_id', p_pack_id,
      'version', extract(epoch from now())::bigint, 'exported_at', now(),
      'course', jsonb_build_object('id', md5('obserp-pack:' || p_pack_id)::uuid, 'track', c.track, 'module_key', c.module_key, 'sort', c.sort,
        'title_th', c.title_th, 'title_en', c.title_en, 'summary_th', c.summary_th, 'summary_en', c.summary_en, 'cover_url', c.cover_url),
      'lessons', coalesce((select jsonb_agg(jsonb_build_object('id', md5('obserp-pack:' || p_pack_id || ':' || l.id)::uuid, 'sort', l.sort, 'stage', l.stage, 'kind', l.kind,
          'published', l.published, 'title_th', l.title_th, 'title_en', l.title_en, 'body_th', l.body_th, 'body_en', l.body_en,
          'video_url', l.video_url, 'duration_s', l.duration_s, 'practice_check', l.practice_check, 'pass_mark', l.pass_mark,
          'questions', coalesce((select jsonb_agg(jsonb_strip_nulls(jsonb_build_object('type', q.qtype, 'prompt_th', q.prompt_th, 'prompt_en', q.prompt_en,
              'choices_th', case when q.qtype in ('single','multi') then to_jsonb(q.choices_th) end, 'choices_en', case when q.qtype in ('single','multi') then to_jsonb(q.choices_en) end,
              'correct_choice', q.correct_choice, 'correct_choices', q.correct_choices, 'accepted_answers', q.accepted_answers,
              'explanation_th', q.explanation_th, 'explanation_en', q.explanation_en)) order by q.sort, q.id)
            from public.learning_quiz_questions q where q.lesson_id = l.id), '[]'::jsonb)
        ) order by l.sort, l.id) from public.learning_lessons l where l.course_id = c.id), '[]'::jsonb)));
end;
$$;

-- Installs or replaces one platform course from a pack. The course is found by pack id (or, for the
-- first pack of a course that predates packs, by its platform course id). Lessons are matched by id, so
-- learner progress survives a new version; lessons the new version drops are deleted, or unpublished
-- when someone already learned them. Field checks are the tables' own.
create function private.learning_import_pack(p_pack jsonb)
returns uuid language plpgsql security definer set search_path = '' as $$
declare pid text := p_pack->>'pack_id'; ver bigint; c jsonb := p_pack->'course'; v_course uuid; v_lesson uuid; cur public.learning_courses;
  l jsonb; keep uuid[] := '{}'; n integer := 0;
  uuid_re constant text := '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$';
begin
  if jsonb_typeof(p_pack) is distinct from 'object' or p_pack->>'format' is distinct from 'obserp.learning-pack' or p_pack->>'format_version' is distinct from '1'
    or coalesce(pid, '') !~ '^[a-z0-9][a-z0-9._-]{1,79}$' or jsonb_typeof(p_pack->'version') is distinct from 'number' or (p_pack->>'version') !~ '^[1-9][0-9]{0,14}$'
    or jsonb_typeof(c) is distinct from 'object' or coalesce(c->>'id', '') !~ uuid_re
    or jsonb_typeof(p_pack->'lessons') is distinct from 'array' or jsonb_array_length(p_pack->'lessons') > 200
    or exists(select 1 from jsonb_array_elements(p_pack->'lessons') x where jsonb_typeof(x) <> 'object' or coalesce(x->>'id', '') !~ uuid_re)
    or (select count(distinct x->>'id') from jsonb_array_elements(p_pack->'lessons') x) <> jsonb_array_length(p_pack->'lessons')
  then raise exception 'Invalid course pack' using errcode = '22023'; end if;
  ver := (p_pack->>'version')::bigint;
  select * into cur from public.learning_courses where org_id is null and pack_id = pid for update;
  if cur.id is null then
    select * into cur from public.learning_courses where id = (c->>'id')::uuid for update;
    if cur.id is not null and (cur.org_id is not null or cur.pack_id is not null) then raise exception 'Course id belongs to another course' using errcode = '22023'; end if;
  end if;
  if cur.pack_version > ver then raise exception 'A newer version of this pack is installed' using errcode = '22023'; end if;
  v_course := coalesce(cur.id, (c->>'id')::uuid);
  insert into public.learning_courses(id, org_id, track, module_key, title_th, title_en, summary_th, summary_en, cover_url, sort, published, pack_id, pack_version)
    values (v_course, null, c->>'track', nullif(c->>'module_key', ''), c->>'title_th', c->>'title_en', coalesce(c->>'summary_th', ''), coalesce(c->>'summary_en', ''),
      nullif(c->>'cover_url', ''), coalesce(nullif(c->>'sort', '')::integer, (select coalesce(max(sort), 0) + 1 from public.learning_courses where org_id is null)), true, pid, ver)
    on conflict (id) do update set track = excluded.track, module_key = excluded.module_key, title_th = excluded.title_th, title_en = excluded.title_en,
      summary_th = excluded.summary_th, summary_en = excluded.summary_en, cover_url = excluded.cover_url, sort = excluded.sort, published = true,
      pack_id = excluded.pack_id, pack_version = excluded.pack_version, updated_at = now();
  for l in select * from jsonb_array_elements(p_pack->'lessons') loop
    n := n + 1;
    v_lesson := (l->>'id')::uuid;
    if exists(select 1 from public.learning_lessons where id = v_lesson and course_id <> v_course) then raise exception 'Lesson id belongs to another course' using errcode = '22023'; end if;
    insert into public.learning_lessons(id, course_id, sort, stage, kind, title_th, title_en, body_th, body_en, video_url, drive_file_id, duration_s, practice_check, pass_mark, published)
      values (v_lesson, v_course, coalesce(nullif(l->>'sort', '')::integer, n), l->>'stage', l->>'kind', l->>'title_th', l->>'title_en',
        coalesce(l->>'body_th', ''), coalesce(l->>'body_en', ''), nullif(l->>'video_url', ''), null, nullif(l->>'duration_s', '')::integer,
        nullif(l->>'practice_check', ''), coalesce(nullif(l->>'pass_mark', '')::integer, 70), coalesce((l->>'published')::boolean, true))
      on conflict (id) do update set sort = excluded.sort, stage = excluded.stage, kind = excluded.kind, title_th = excluded.title_th, title_en = excluded.title_en,
        body_th = excluded.body_th, body_en = excluded.body_en, video_url = excluded.video_url, drive_file_id = null, duration_s = excluded.duration_s,
        practice_check = excluded.practice_check, pass_mark = excluded.pass_mark, published = excluded.published, updated_at = now();
    perform private.learning_put_questions(v_lesson, coalesce(l->'questions', '[]'::jsonb));
    keep := keep || v_lesson;
  end loop;
  update public.learning_lessons x set published = false, updated_at = now() where x.course_id = v_course and x.id <> all(keep)
    and (exists(select 1 from public.learning_progress p where p.lesson_id = x.id) or exists(select 1 from public.learning_quiz_attempts a where a.lesson_id = x.id));
  delete from public.learning_lessons x where x.course_id = v_course and x.id <> all(keep)
    and not exists(select 1 from public.learning_progress p where p.lesson_id = x.id) and not exists(select 1 from public.learning_quiz_attempts a where a.lesson_id = x.id);
  return v_course;
end;
$$;

-- The machine operator (installation owner) installs packs for every workspace on this machine.
create function public.learning_import_pack(p_pack jsonb)
returns jsonb language plpgsql volatile security definer set search_path = '' as $$
declare v_id uuid;
begin
  if (select auth.uid()) is null or not public.current_machine_operator() then raise exception 'Machine operator required' using errcode = '42501'; end if;
  if p_pack is null or octet_length(p_pack::text) > 5242880 then raise exception 'Invalid course pack' using errcode = '22023'; end if;
  v_id := private.learning_import_pack(p_pack);
  return jsonb_build_object('ok', true, 'id', v_id, 'pack_id', p_pack->>'pack_id', 'version', (p_pack->>'version')::bigint);
end;
$$;

revoke all on function private.learning_norm(text), private.learning_grade(public.learning_quiz_questions,jsonb), private.learning_put_questions(uuid,jsonb),
  private.learning_import_pack(jsonb) from public,anon,authenticated,service_role;
revoke all on function public.learning_export_pack(uuid,uuid,text), public.learning_import_pack(jsonb) from public,anon,service_role;
grant execute on function public.learning_export_pack(uuid,uuid,text), public.learning_import_pack(jsonb) to authenticated;
comment on function public.learning_export_pack(uuid,uuid,text) is 'Owner/admin: one own course as a course pack (with answer keys) for BBN to publish.';
comment on function public.learning_import_pack(jsonb) is 'Machine operator: install or replace a platform course from a course pack.';
comment on function public.learning_manage(uuid,jsonb) is 'Owner/admin: save/publish/delete/reorder own courses and lessons, replace quiz questions, grade written answers.';
