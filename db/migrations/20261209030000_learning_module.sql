-- In-product learning: short lessons in three stages (start -> try -> apply), quizzes scored in SQL and
-- practice steps checked against the learner's own records. Files only; administrator applies.
-- Every table is server-only: callers use learning_catalog / learning_command / learning_stats.
-- org_id null on a course = BBN platform content, written only by migrations; non-null = a workspace's own course.
create table public.learning_courses (
  id uuid primary key default gen_random_uuid(),
  org_id uuid references public.organizations(id) on delete cascade,
  track text not null check (track in ('product','ai_basics')),
  module_key text check (module_key ~ '^[a-z_]{1,40}$'),
  title_th text not null check (length(btrim(title_th)) between 1 and 200),
  title_en text not null check (length(btrim(title_en)) between 1 and 200),
  summary_th text not null default '' check (length(summary_th) <= 2000),
  summary_en text not null default '' check (length(summary_en) <= 2000),
  sort integer not null default 0,
  published boolean not null default false,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);
create index learning_courses_org on public.learning_courses(org_id, sort);

create table public.learning_lessons (
  id uuid primary key default gen_random_uuid(),
  course_id uuid not null references public.learning_courses(id) on delete cascade,
  sort integer not null default 0,
  stage text not null check (stage in ('start','try','apply')),
  kind text not null check (kind in ('video','quiz','interactive','practice')),
  title_th text not null check (length(btrim(title_th)) between 1 and 200),
  title_en text not null check (length(btrim(title_en)) between 1 and 200),
  body_th text not null default '' check (length(body_th) <= 20000),
  body_en text not null default '' check (length(body_en) <= 20000),
  video_url text check (video_url ~ '^https://' and length(video_url) <= 2000),
  drive_file_id uuid references public.drive_files(id) on delete set null,
  duration_s integer check (duration_s between 1 and 86400),
  -- Server-side key resolved by private.learning_practice_done against the learner's real records.
  practice_check text check (practice_check in ('first_client','first_deal','first_quote','first_activity','first_expense')),
  published boolean not null default true,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  check ((kind = 'practice') = (practice_check is not null))
);
create index learning_lessons_course on public.learning_lessons(course_id, sort);
create index learning_lessons_drive_file on public.learning_lessons(drive_file_id);

create table public.learning_quiz_questions (
  id uuid primary key default gen_random_uuid(),
  lesson_id uuid not null references public.learning_lessons(id) on delete cascade,
  sort integer not null default 0,
  prompt_th text not null check (length(btrim(prompt_th)) between 1 and 1000),
  prompt_en text not null check (length(btrim(prompt_en)) between 1 and 1000),
  choices_th text[] not null check (cardinality(choices_th) between 2 and 6 and array_position(choices_th, null) is null),
  choices_en text[] not null check (cardinality(choices_en) between 2 and 6 and array_position(choices_en, null) is null),
  correct_choice integer not null,
  explanation_th text not null default '' check (length(explanation_th) <= 2000),
  explanation_en text not null default '' check (length(explanation_en) <= 2000),
  check (cardinality(choices_th) = cardinality(choices_en)),
  check (correct_choice >= 0 and correct_choice < cardinality(choices_th))
);
create index learning_quiz_questions_lesson on public.learning_quiz_questions(lesson_id, sort);

-- Lessons are retired with published=false; progress keeps its lesson (no cascade) so analytics survive.
create table public.learning_progress (
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  lesson_id uuid not null references public.learning_lessons(id),
  status text not null default 'started' check (status in ('started','completed')),
  video_position_s integer not null default 0 check (video_position_s between 0 and 86400),
  best_score integer check (best_score between 0 and 100),
  started_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  completed_at timestamptz,
  primary key (org_id, user_id, lesson_id),
  check ((status = 'completed') = (completed_at is not null))
);
create index learning_progress_user on public.learning_progress(user_id);
create index learning_progress_lesson on public.learning_progress(lesson_id, org_id);

-- Append-only: the command inserts; nothing updates or deletes except account/workspace erasure cascades.
create table public.learning_quiz_attempts (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  lesson_id uuid not null references public.learning_lessons(id),
  answers jsonb not null check (jsonb_typeof(answers) = 'array'),
  correct integer not null check (correct >= 0),
  total integer not null check (total > 0 and correct <= total),
  score integer not null check (score between 0 and 100),
  passed boolean not null,
  created_at timestamptz not null default now()
);
create index learning_quiz_attempts_learner on public.learning_quiz_attempts(org_id, user_id, lesson_id, created_at);
create index learning_quiz_attempts_user on public.learning_quiz_attempts(user_id);
create index learning_quiz_attempts_lesson on public.learning_quiz_attempts(lesson_id, org_id);

do $$ declare t text; begin
  foreach t in array array['learning_courses','learning_lessons','learning_quiz_questions','learning_progress','learning_quiz_attempts'] loop
    execute format('alter table public.%I enable row level security', t);
    execute format('alter table public.%I force row level security', t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role', t);
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))', t);
  end loop;
  foreach t in array array['learning_courses','learning_progress','learning_quiz_attempts'] loop
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[])) with check (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))', t);
  end loop;
end $$;
insert into private.guardrail_table_rules(schema_name, table_name, access_kind, read_modules, write_modules, reason) values
  ('public','learning_courses','server_only','{}','{}','Platform and workspace courses; learning_catalog only'),
  ('public','learning_lessons','server_only','{}','{}','Lesson content; learning_catalog only'),
  ('public','learning_quiz_questions','server_only','{}','{}','Holds answer keys; never readable by learners'),
  ('public','learning_progress','server_only','{}','{}','Learner progress; learning_command writes, learning_stats aggregates'),
  ('public','learning_quiz_attempts','server_only','{}','{}','Append-only quiz attempts scored in SQL');
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('learning_progress','user_id','personal','unverified',false),
  ('learning_progress','best_score','personal','unverified',false),
  ('learning_quiz_attempts','user_id','personal','unverified',false),
  ('learning_quiz_attempts','answers','personal','unverified',false),
  ('learning_quiz_attempts','score','personal','unverified',false);

-- A lesson the caller's workspace may see: published, in a published platform course or the workspace's own.
create function private.learning_visible_lesson(p_org_id uuid, p_lesson_id uuid)
returns public.learning_lessons language sql stable security definer set search_path = '' as $$
  select l.* from public.learning_lessons l join public.learning_courses c on c.id = l.course_id
  where l.id = p_lesson_id and l.published and c.published and (c.org_id is null or c.org_id = p_org_id);
$$;

-- Practice checks look only at records the learner owns in this workspace, created since the lesson was started,
-- so "apply" measures new work rather than history.
create function private.learning_practice_done(p_org_id uuid, p_user uuid, p_check text, p_since timestamptz)
returns boolean language sql stable security definer set search_path = '' as $$
  select case p_check
    when 'first_client' then exists(select 1 from public.clients where org_id = p_org_id and owner = p_user and created_at >= p_since)
    when 'first_deal' then exists(select 1 from public.deals where org_id = p_org_id and owner = p_user and created_at >= p_since)
    when 'first_quote' then exists(select 1 from public.quotes where org_id = p_org_id and owner = p_user and created_at >= p_since)
    when 'first_activity' then exists(select 1 from public.activities where org_id = p_org_id and owner = p_user and created_at >= p_since)
    when 'first_expense' then exists(select 1 from public.expense_claims where org_id = p_org_id and employee = p_user and created_at >= p_since)
    else false end;
$$;

-- Catalogue plus the caller's own progress. Never includes answer keys or explanations.
create function public.learning_catalog(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path = '' as $$
declare actor uuid := (select auth.uid());
begin
  if actor is null or not private.is_org_member(p_org_id) then raise exception 'Workspace membership required' using errcode = '42501'; end if;
  return jsonb_build_object('courses', coalesce((
    select jsonb_agg(jsonb_build_object(
      'id', c.id, 'platform', c.org_id is null, 'track', c.track, 'module_key', c.module_key,
      'title_th', c.title_th, 'title_en', c.title_en, 'summary_th', c.summary_th, 'summary_en', c.summary_en,
      'lessons', coalesce((
        select jsonb_agg(jsonb_build_object(
          'id', l.id, 'sort', l.sort, 'stage', l.stage, 'kind', l.kind,
          'title_th', l.title_th, 'title_en', l.title_en, 'body_th', l.body_th, 'body_en', l.body_en,
          'video_url', l.video_url,
          -- A drive file is offered only from the course's own workspace; the drive module still checks access.
          'drive_file_id', case when c.org_id is not null and exists(select 1 from public.drive_files f where f.id = l.drive_file_id and f.org_id = c.org_id) then l.drive_file_id end,
          'duration_s', l.duration_s, 'practice_check', l.practice_check,
          'question_count', (select count(*) from public.learning_quiz_questions q where q.lesson_id = l.id),
          'progress', (select jsonb_build_object('status', p.status, 'video_position_s', p.video_position_s, 'best_score', p.best_score,
              'started_at', p.started_at, 'completed_at', p.completed_at)
            from public.learning_progress p where p.org_id = p_org_id and p.user_id = actor and p.lesson_id = l.id)
        ) order by l.sort, l.id) from public.learning_lessons l where l.course_id = c.id and l.published), '[]'::jsonb)
    ) order by c.org_id is not null, c.sort, c.id)
    from public.learning_courses c where c.published and (c.org_id is null or c.org_id = p_org_id)), '[]'::jsonb));
end;
$$;

create function public.learning_command(p_org_id uuid, p_input jsonb)
returns jsonb language plpgsql volatile security definer set search_path = '' as $$
declare actor uuid := (select auth.uid()); op text := p_input->>'operation'; l public.learning_lessons;
  p public.learning_progress; answers jsonb; results jsonb; n_correct integer; n_total integer; pct integer; pass boolean;
  pos integer;
begin
  if actor is null or not private.is_org_member(p_org_id) then raise exception 'Workspace membership required' using errcode = '42501'; end if;
  if p_input is null or jsonb_typeof(p_input) <> 'object' or octet_length(p_input::text) > 16384 then raise exception 'Invalid input' using errcode = '22023'; end if;
  if coalesce(p_input->>'lesson_id', '') !~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' then raise exception 'Invalid lesson' using errcode = '22023'; end if;
  l := private.learning_visible_lesson(p_org_id, (p_input->>'lesson_id')::uuid);
  if l.id is null then raise exception 'Lesson not found' using errcode = '22023'; end if;
  -- One row lock per learner and lesson serializes retries across tabs and devices.
  insert into public.learning_progress(org_id, user_id, lesson_id) values (p_org_id, actor, l.id) on conflict do nothing;
  select * into p from public.learning_progress where org_id = p_org_id and user_id = actor and lesson_id = l.id for update;

  if op = 'start' then
    update public.learning_progress set updated_at = now() where org_id = p_org_id and user_id = actor and lesson_id = l.id returning * into p;
    return jsonb_build_object('ok', true, 'progress', to_jsonb(p) - 'org_id' - 'user_id',
      'questions', case when l.kind = 'quiz' then coalesce((select jsonb_agg(jsonb_build_object('id', q.id, 'prompt_th', q.prompt_th, 'prompt_en', q.prompt_en,
        'choices_th', q.choices_th, 'choices_en', q.choices_en) order by q.sort, q.id) from public.learning_quiz_questions q where q.lesson_id = l.id), '[]'::jsonb) end);

  elsif op = 'video_progress' then
    if l.kind <> 'video' or jsonb_typeof(p_input->'position_s') is distinct from 'number' or (p_input->>'position_s') !~ '^[0-9]{1,5}$' then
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
      jsonb_agg(jsonb_build_object('question_id', r.id, 'correct', r.correct, 'explanation_th', r.explanation_th, 'explanation_en', r.explanation_en) order by r.n)
      into n_correct, answers, results
    from (select q.id, q.n, q.explanation_th, q.explanation_en, answers->(q.n::integer - 1) as choice,
        answers->(q.n::integer - 1) = to_jsonb(q.correct_choice) as correct
      from (select x.*, row_number() over (order by x.sort, x.id) n from public.learning_quiz_questions x where x.lesson_id = l.id) q) r;
    pct := round(100.0 * n_correct / n_total);
    pass := pct >= 70;
    insert into public.learning_quiz_attempts(org_id, user_id, lesson_id, answers, correct, total, score, passed)
      values (p_org_id, actor, l.id, answers, n_correct, n_total, pct, pass);
    update public.learning_progress set best_score = greatest(coalesce(best_score, 0), pct), updated_at = now(),
      status = case when pass then 'completed' else status end, completed_at = case when pass then coalesce(completed_at, now()) else completed_at end
      where org_id = p_org_id and user_id = actor and lesson_id = l.id returning * into p;
    return jsonb_build_object('ok', true, 'score', pct, 'passed', pass, 'results', results, 'progress', to_jsonb(p) - 'org_id' - 'user_id');

  elsif op = 'check_practice' then
    if l.kind <> 'practice' then raise exception 'Not a practice step' using errcode = '22023'; end if;
    pass := private.learning_practice_done(p_org_id, actor, l.practice_check, p.started_at);
    update public.learning_progress set updated_at = now(),
      status = case when pass then 'completed' else status end, completed_at = case when pass then coalesce(completed_at, now()) else completed_at end
      where org_id = p_org_id and user_id = actor and lesson_id = l.id returning * into p;
    return jsonb_build_object('ok', true, 'passed', pass, 'progress', to_jsonb(p) - 'org_id' - 'user_id');

  elsif op = 'complete' then
    -- Quizzes and practice complete only through their own checks; a video needs 80% watched when its length is known.
    if l.kind not in ('video','interactive') or (l.kind = 'video' and l.duration_s is not null and p.video_position_s < l.duration_s * 0.8) then
      raise exception 'Lesson cannot be completed yet' using errcode = '55000'; end if;
    update public.learning_progress set status = 'completed', completed_at = coalesce(completed_at, now()), updated_at = now()
      where org_id = p_org_id and user_id = actor and lesson_id = l.id returning * into p;

  else raise exception 'Invalid operation' using errcode = '22023';
  end if;
  return jsonb_build_object('ok', true, 'progress', to_jsonb(p) - 'org_id' - 'user_id');
end;
$$;

-- Owner/admin view of the workspace's learning: per lesson and per member. Raw rows stay server-side for analytics.
create function public.learning_stats(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path = '' as $$
begin
  if (select auth.uid()) is null or not private.is_org_staff(p_org_id) then raise exception 'Administrator required' using errcode = '42501'; end if;
  return jsonb_build_object(
    'lessons', coalesce((select jsonb_agg(jsonb_build_object('lesson_id', s.lesson_id, 'course_id', s.course_id, 'title_th', s.title_th, 'title_en', s.title_en,
        'stage', s.stage, 'kind', s.kind, 'started', s.started, 'completed', s.completed, 'attempts', s.attempts, 'avg_best_score', s.avg_best_score) order by s.course_id, s.sort, s.lesson_id)
      from (select l.id lesson_id, l.course_id, l.title_th, l.title_en, l.stage, l.kind, l.sort,
          count(p.user_id) started, count(p.user_id) filter (where p.status = 'completed') completed,
          (select count(*) from public.learning_quiz_attempts a where a.org_id = p_org_id and a.lesson_id = l.id) attempts,
          round(avg(p.best_score), 1) avg_best_score
        from public.learning_lessons l join public.learning_courses c on c.id = l.course_id
        left join public.learning_progress p on p.org_id = p_org_id and p.lesson_id = l.id
        where c.org_id is null or c.org_id = p_org_id
        group by l.id) s where s.started > 0), '[]'::jsonb),
    'members', coalesce((select jsonb_agg(jsonb_build_object('user_id', m.user_id, 'name', coalesce(pr.full_name, ''),
        'started', coalesce(x.started, 0), 'completed', coalesce(x.completed, 0), 'last_activity_at', x.last_activity_at) order by x.last_activity_at desc nulls last, m.user_id)
      from public.memberships m left join public.profiles pr on pr.id = m.user_id
      left join (select p.user_id, count(*) started, count(*) filter (where p.status = 'completed') completed, max(p.updated_at) last_activity_at
        from public.learning_progress p where p.org_id = p_org_id group by p.user_id) x on x.user_id = m.user_id
      where m.org_id = p_org_id and m.deactivated_at is null), '[]'::jsonb));
end;
$$;

revoke all on function private.learning_visible_lesson(uuid,uuid), private.learning_practice_done(uuid,uuid,text,timestamptz) from public,anon,authenticated,service_role;
revoke all on function public.learning_catalog(uuid), public.learning_command(uuid,jsonb), public.learning_stats(uuid) from public,anon,service_role;
grant execute on function public.learning_catalog(uuid), public.learning_command(uuid,jsonb), public.learning_stats(uuid) to authenticated;
comment on function public.learning_catalog(uuid) is 'Published platform and workspace lessons with the caller''s progress; never answer keys.';
comment on function public.learning_command(uuid,jsonb) is 'Learner command: start, video_progress, submit_quiz (scored in SQL), check_practice (own records), complete.';
comment on function public.learning_stats(uuid) is 'Owner/admin learning aggregates per lesson and per active member.';
