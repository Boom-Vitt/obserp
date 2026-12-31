-- BoomBigNose ERP company arcade, catalogue version 1. Files only; administrator applies.
create table public.company_ranking_settings (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  weights jsonb not null default '{"sales":30,"activities":20,"documents":20,"tasks":20,"games":10}',
  caps jsonb not null default '{"sales":10,"activities":40,"documents":30,"tasks":20,"games":500}',
  visibility text not null default 'admins' check (visibility in ('everyone','top_n','admins')),
  top_n integer not null default 10 check (top_n between 1 and 100)
);
create function private.company_metric_config(value jsonb, minimum integer, maximum integer)
returns boolean language plpgsql immutable set search_path = '' as $$
declare k text; v jsonb;
begin
  if value is null or jsonb_typeof(value) <> 'object' then return false; end if;
  if (select count(*) from jsonb_object_keys(value)) <> 5 then return false; end if;
  foreach k in array array['sales','activities','documents','tasks','games'] loop
    v := value->k;
    if v is null or jsonb_typeof(v) <> 'number' or v::text !~ '^[0-9]+$' then return false; end if;
    if v::numeric < minimum or v::numeric > maximum then return false; end if;
  end loop;
  return true;
end;
$$;
alter table public.company_ranking_settings add check (private.company_metric_config(weights,0,100));
alter table public.company_ranking_settings add check (private.company_metric_config(caps,1,1000000));

create table public.company_ranking_opt_out (
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  hidden boolean not null default true,
  primary key(org_id,user_id)
);
create table public.company_quiz_questions (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  locale text not null check (locale in ('th','en')),
  prompt text not null check (length(btrim(prompt)) between 1 and 500),
  choices text[] not null check (cardinality(choices) between 2 and 4 and array_position(choices,null) is null),
  active boolean not null default true,
  unique(org_id,id)
);
create table public.company_quiz_answers (
  org_id uuid not null,
  question_id uuid primary key,
  correct_choice integer not null check (correct_choice between 0 and 3),
  foreign key(org_id,question_id) references public.company_quiz_questions(org_id,id) on delete cascade
);
create table public.company_game_sessions (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  game text not null check(game in ('quiz','reaction','typing')),
  day date not null,
  started_at timestamptz not null default clock_timestamp(),
  available_at timestamptz not null,
  expires_at timestamptz not null,
  finished_at timestamptz,
  challenge jsonb not null,
  unique(org_id,id),
  check(expires_at > started_at and available_at >= started_at)
);
create unique index company_quiz_daily_attempt on public.company_game_sessions(org_id,user_id,day) where game='quiz';
create index company_game_daily_attempts on public.company_game_sessions(org_id,user_id,day,started_at desc);
create table public.company_game_solutions (
  org_id uuid not null,
  session_id uuid primary key,
  solution jsonb not null,
  foreign key(org_id,session_id) references public.company_game_sessions(org_id,id) on delete cascade
);
create table public.company_points_ledger (
  session_id uuid primary key,
  org_id uuid not null,
  user_id uuid not null references auth.users(id) on delete cascade,
  day date not null,
  points integer not null check(points between 0 and 100),
  created_at timestamptz not null default clock_timestamp(),
  foreign key(org_id,session_id) references public.company_game_sessions(org_id,id) on delete cascade
);
create index company_points_period on public.company_points_ledger(org_id,created_at,user_id);
create index company_points_daily on public.company_points_ledger(org_id,user_id,day);

do $$ declare t text; begin
  foreach t in array array['company_ranking_settings','company_ranking_opt_out','company_quiz_questions','company_quiz_answers','company_game_sessions','company_game_solutions','company_points_ledger'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('grant select on public.%I to authenticated',t);
  end loop;
end $$;
create policy company_settings_read on public.company_ranking_settings for select to authenticated
  using(private.is_org_member(org_id));
create policy company_opt_out_read on public.company_ranking_opt_out for select to authenticated
  using(private.is_org_member(org_id) and (user_id=(select auth.uid()) or private.is_org_staff(org_id)));
create policy company_questions_read on public.company_quiz_questions for select to authenticated
  using(private.is_org_member(org_id) and private.is_org_staff(org_id));
create policy company_answers_read on public.company_quiz_answers for select to authenticated
  using(private.is_org_member(org_id) and private.is_org_staff(org_id));
create policy company_sessions_read on public.company_game_sessions for select to authenticated
  using(private.is_org_member(org_id) and (user_id=(select auth.uid()) or private.is_org_staff(org_id)));
create policy company_solutions_read on public.company_game_solutions for select to authenticated
  using(private.is_org_member(org_id) and private.is_org_staff(org_id));
create policy company_points_read on public.company_points_ledger for select to authenticated
  using(private.is_org_member(org_id) and (user_id=(select auth.uid()) or private.is_org_staff(org_id)));

-- Historical done tasks have no reliable completion time: leave them unknown.
alter table public.project_tasks add column completed_at timestamptz;
create function private.company_task_completion()
returns trigger language plpgsql set search_path = '' as $$
begin
  if tg_op='INSERT' then
    new.completed_at := case when new.done and new.status='done' then clock_timestamp() end;
  elsif new.done and new.status='done' then
    new.completed_at := case when old.done and old.status='done' then old.completed_at else clock_timestamp() end;
  else new.completed_at := null;
  end if;
  return new;
end;
$$;
create trigger company_task_completion before insert or update on public.project_tasks
  for each row execute function private.company_task_completion();

create function private.company_ranking_score(metrics jsonb, weights jsonb, caps jsonb)
returns numeric language sql immutable set search_path = '' as $$
  select coalesce(round(100 * sum((weights->>k)::numeric * least(greatest((metrics->>k)::numeric,0),(caps->>k)::numeric) / (caps->>k)::numeric)
    / nullif(sum((weights->>k)::numeric),0),2),0)
  from unnest(array['sales','activities','documents','tasks','games']) k;
$$;

-- Narrow aggregate projection: no amounts, contents, salaries or HR tables.
create function public.company_arcade_snapshot(p_org_id uuid, p_period text default 'weekly')
returns jsonb language plpgsql stable security definer set search_path = '' as $$
declare cfg public.company_ranking_settings; start_at timestamptz; end_at timestamptz; result jsonb; staff boolean;
begin
  if not private.is_org_member(p_org_id) then raise exception 'Workspace membership required' using errcode='42501'; end if;
  if p_period not in ('weekly','monthly','games') or p_period is null then raise exception 'Invalid period' using errcode='22023'; end if;
  staff := private.is_org_staff(p_org_id);
  select * into cfg from public.company_ranking_settings where org_id=p_org_id;
  if not found then
    cfg.weights := '{"sales":30,"activities":20,"documents":20,"tasks":20,"games":10}';
    cfg.caps := '{"sales":10,"activities":40,"documents":30,"tasks":20,"games":500}';
    cfg.visibility := 'admins'; cfg.top_n := 10;
  end if;
  if p_period <> 'games' then
    start_at := date_trunc(case when p_period='weekly' then 'week' else 'month' end,now() at time zone 'Asia/Bangkok') at time zone 'Asia/Bangkok';
    end_at := ((start_at at time zone 'Asia/Bangkok') + case when p_period='weekly' then interval '7 days' else interval '1 month' end) at time zone 'Asia/Bangkok';
  end if;
  with events as (
    select d.owner actor,'sales' metric,1::bigint value from public.deals d
      where p_period<>'games' and d.org_id=p_org_id and d.stage='won' and d.won_at>=start_at and d.won_at<end_at
    union all select a.owner,'activities',1 from public.activities a
      where p_period<>'games' and a.org_id=p_org_id and a.created_at>=start_at and a.created_at<end_at
    union all select d.created_by,'documents',1 from public.stock_documents d
      where p_period<>'games' and d.org_id=p_org_id and d.created_at>=start_at and d.created_at<end_at
    union all select e.employee,'documents',1 from public.expense_claims e
      where p_period<>'games' and e.org_id=p_org_id and e.created_at>=start_at and e.created_at<end_at
    union all select e.decided_by,'documents',1 from public.expense_claims e
      where p_period<>'games' and e.org_id=p_org_id and e.decided_at>=start_at and e.decided_at<end_at and e.decided_by<>e.employee
    union all select t.assignee,'tasks',1 from public.project_tasks t
      where p_period<>'games' and t.org_id=p_org_id and t.done and t.status='done' and t.completed_at>=start_at and t.completed_at<end_at
      and (t.completed_at at time zone 'Asia/Bangkok')::date<=t.due_date
    union all select p.user_id,'games',p.points from public.company_points_ledger p
      where p.org_id=p_org_id and (p_period='games' or (p.created_at>=start_at and p.created_at<end_at))
  ), totals as (
    select m.user_id,coalesce(p.full_name,'') name,coalesce(o.hidden,false) hidden,
      jsonb_build_object('sales',coalesce(sum(e.value) filter(where e.metric='sales'),0),
        'activities',coalesce(sum(e.value) filter(where e.metric='activities'),0),
        'documents',coalesce(sum(e.value) filter(where e.metric='documents'),0),
        'tasks',coalesce(sum(e.value) filter(where e.metric='tasks'),0),
        'games',coalesce(sum(e.value) filter(where e.metric='games'),0)) metrics
    from public.memberships m left join public.profiles p on p.id=m.user_id
    left join public.company_ranking_opt_out o on o.org_id=m.org_id and o.user_id=m.user_id
    left join events e on e.actor=m.user_id where m.org_id=p_org_id group by m.user_id,p.full_name,o.hidden
  ), scores as (
    select *,case when p_period='games' then (metrics->>'games')::numeric else private.company_ranking_score(metrics,cfg.weights,cfg.caps) end score from totals
  ), ranked as (
    select *,dense_rank() over(order by score desc) rank,row_number() over(order by score desc,user_id) position from scores
  ), visible as (
    select * from ranked where user_id=(select auth.uid()) or staff or
      (not hidden and (cfg.visibility='everyone' or (cfg.visibility='top_n' and position<=cfg.top_n)))
  )
  select coalesce(jsonb_agg(jsonb_build_object('user_id',user_id,'name',name,'rank',rank,'score',score,
    'game_points',(metrics->>'games')::bigint,'is_self',user_id=(select auth.uid()),'hidden',hidden) order by rank,user_id),'[]'::jsonb)
    into result from visible;
  return jsonb_build_object('settings',jsonb_build_object('weights',cfg.weights,'caps',cfg.caps,'visibility',cfg.visibility,'top_n',cfg.top_n),
    'opt_out',coalesce((select hidden from public.company_ranking_opt_out where org_id=p_org_id and user_id=(select auth.uid())),false),
    'rows',result,'period_start',start_at,'period_end',end_at,'questions',case when staff then coalesce((
      select jsonb_agg(jsonb_build_object('id',q.id,'locale',q.locale,'prompt',q.prompt,'choices',q.choices,'active',q.active,'correct_choice',a.correct_choice) order by q.id)
      from public.company_quiz_questions q join public.company_quiz_answers a on a.org_id=q.org_id and a.question_id=q.id where q.org_id=p_org_id and q.active),'[]'::jsonb) else '[]'::jsonb end);
end;
$$;

create function public.company_arcade_command(p_org_id uuid, p_input jsonb)
returns jsonb language plpgsql volatile security definer set search_path = '' as $$
declare actor uuid := (select auth.uid()); op text := p_input->>'operation'; g text; lang text;
  today date;
  moment timestamptz; s public.company_game_sessions; solution jsonb; challenge jsonb; answers jsonb;
  q record; score integer := 0; spent numeric; max_daily integer; question_id uuid; choices text[];
begin
  if actor is null or not private.is_org_member(p_org_id) then raise exception 'Workspace membership required' using errcode='42501'; end if;
  if p_input is null or jsonb_typeof(p_input)<>'object' or octet_length(p_input::text)>16384 then raise exception 'Invalid input' using errcode='22023'; end if;
  -- One actor lock serializes starts, daily caps and retries across tabs/devices.
  perform 1 from public.memberships where org_id=p_org_id and user_id=actor for update;
  if not found then raise exception 'Workspace membership required' using errcode='42501'; end if;
  moment := clock_timestamp();
  today := (moment at time zone 'Asia/Bangkok')::date;
  if op='opt_out' then
    if jsonb_typeof(p_input->'hidden') is distinct from 'boolean' then raise exception 'Invalid privacy' using errcode='22023'; end if;
    insert into public.company_ranking_opt_out(org_id,user_id,hidden) values(p_org_id,actor,(p_input->>'hidden')::boolean)
      on conflict(org_id,user_id) do update set hidden=excluded.hidden;
  elsif op in ('settings','question','disable_question') then
    if not private.is_org_staff(p_org_id) then raise exception 'Administrator required' using errcode='42501'; end if;
    if op='settings' then
      if not private.company_metric_config(p_input->'settings'->'weights',0,100) or not private.company_metric_config(p_input->'settings'->'caps',1,1000000) then raise exception 'Invalid settings' using errcode='22023'; end if;
      insert into public.company_ranking_settings(org_id,weights,caps,visibility,top_n)
        values(p_org_id,p_input->'settings'->'weights',p_input->'settings'->'caps',p_input->'settings'->>'visibility',(p_input->'settings'->>'top_n')::integer)
        on conflict(org_id) do update set weights=excluded.weights,caps=excluded.caps,visibility=excluded.visibility,top_n=excluded.top_n;
    elsif op='disable_question' then
      update public.company_quiz_questions set active=false where org_id=p_org_id and id=(p_input->>'question_id')::uuid;
    else
      if (select count(*) from public.company_quiz_questions where org_id=p_org_id and active)>=500 then raise exception 'Question limit' using errcode='P0001'; end if;
      if jsonb_typeof(p_input->'choices') is distinct from 'array' or jsonb_array_length(p_input->'choices') not between 2 and 4 then raise exception 'Invalid choices' using errcode='22023'; end if;
      if exists(select 1 from jsonb_array_elements(p_input->'choices') v where jsonb_typeof(v)<>'string' or length(btrim(v#>>'{}')) not between 1 and 160) then raise exception 'Invalid choices' using errcode='22023'; end if;
      select array_agg(v) into choices from jsonb_array_elements_text(p_input->'choices') v;
      if (select count(distinct v) from unnest(choices) v)<>cardinality(choices) or
        (p_input->>'correct_choice') !~ '^[0-3]$' or (p_input->>'correct_choice')::integer>=cardinality(choices) then raise exception 'Invalid answer' using errcode='22023'; end if;
      insert into public.company_quiz_questions(org_id,locale,prompt,choices) values(p_org_id,p_input->>'locale',btrim(p_input->>'prompt'),choices) returning id into question_id;
      insert into public.company_quiz_answers(org_id,question_id,correct_choice) values(p_org_id,question_id,(p_input->>'correct_choice')::integer);
    end if;
  elsif op='start' then
    g := p_input->>'game'; lang := p_input->>'locale';
    if g is null or g not in ('quiz','reaction','typing') or lang is null or lang not in ('th','en') then raise exception 'Invalid game' using errcode='22023'; end if;
    select * into s from public.company_game_sessions where org_id=p_org_id and user_id=actor and game=g and day=today
      and (g='quiz' or (finished_at is null and expires_at>moment)) order by started_at desc limit 1;
    if found then
      return jsonb_build_object('ok',true,'session',jsonb_build_object('id',s.id,'game',s.game,'challenge',s.challenge,'wait_ms',greatest(0,ceil(extract(epoch from(s.available_at-moment))*1000)),'finished',s.finished_at is not null or s.expires_at<=moment));
    end if;
    if (select count(*) from public.company_game_sessions where org_id=p_org_id and user_id=actor and game=g and day=today)>=10 or
      exists(select 1 from public.company_game_sessions where org_id=p_org_id and user_id=actor and started_at>moment-interval '2 seconds') then raise exception 'Daily or rate limit' using errcode='P0001'; end if;
    if g='quiz' then
      challenge := '{"questions":[]}'; solution := '[]';
      for q in select a.correct_choice,b.prompt,b.choices from public.company_quiz_questions b join public.company_quiz_answers a on a.org_id=b.org_id and a.question_id=b.id
        where b.org_id=p_org_id and b.active and b.locale=lang order by md5(b.id::text||today::text) limit 5 loop
        challenge := jsonb_set(challenge,'{questions}',(challenge->'questions')||jsonb_build_array(jsonb_build_object('prompt',q.prompt,'choices',q.choices)));
        solution := solution||jsonb_build_array(q.correct_choice);
      end loop;
      if jsonb_array_length(solution)=0 then raise exception 'No questions available' using errcode='P0001'; end if;
    elsif g='typing' then
      solution := to_jsonb(case when lang='th' then 'ทำงานร่วมกัน เติบโตไปด้วยกัน' else 'Together we build a better company' end);
      challenge := jsonb_build_object('text',solution);
    else challenge := '{}'; solution := 'null';
    end if;
    insert into public.company_game_sessions(org_id,user_id,game,day,started_at,available_at,expires_at,challenge)
      values(p_org_id,actor,g,today,moment,moment+case when g='reaction' then (1500+floor(random()*2000)) * interval '1 millisecond' else interval '0 seconds' end,moment+interval '10 minutes',challenge) returning * into s;
    insert into public.company_game_solutions(org_id,session_id,solution) values(p_org_id,s.id,solution);
    return jsonb_build_object('ok',true,'session',jsonb_build_object('id',s.id,'game',g,'challenge',challenge,'wait_ms',greatest(0,ceil(extract(epoch from(s.available_at-clock_timestamp()))*1000)),'finished',false));
  elsif op='finish' then
    select * into s from public.company_game_sessions where org_id=p_org_id and user_id=actor and id=(p_input->>'session_id')::uuid for update;
    if not found then raise exception 'Session not found' using errcode='22023'; end if;
    if s.finished_at is not null then
      return jsonb_build_object('ok',true,'points',coalesce((select points from public.company_points_ledger where session_id=s.id),0));
    end if;
    select a.solution into solution from public.company_game_solutions a where a.org_id=p_org_id and a.session_id=s.id;
    spent := extract(epoch from(moment-s.available_at))*1000;
    if moment<s.expires_at and today=s.day then
      if s.game='quiz' and spent>=1000 then
        answers := p_input->'answer';
        if jsonb_typeof(answers)='array' and jsonb_array_length(answers)=jsonb_array_length(solution) then
          select count(*)*20 into score from jsonb_array_elements(solution) with ordinality a(v,n)
            where answers->(a.n::integer-1)=a.v;
        end if;
      elsif s.game='reaction' and spent between 150 and 3000 then score := greatest(5,50-floor(spent/75)::integer);
      elsif s.game='typing' and jsonb_typeof(p_input->'answer')='string' and
        normalize(p_input->>'answer',NFC)=normalize(solution#>>'{}',NFC) and spent>=greatest(1200,length(solution#>>'{}')*35) then
        score := greatest(5,least(50,floor(50000/spent)::integer));
      end if;
    end if;
    select greatest(0,200-coalesce(sum(points),0)) into max_daily from public.company_points_ledger where org_id=p_org_id and user_id=actor and day=today;
    score := least(score,max_daily);
    update public.company_game_sessions set finished_at=moment where id=s.id;
    insert into public.company_points_ledger(session_id,org_id,user_id,day,points,created_at) values(s.id,p_org_id,actor,s.day,score,moment);
    return jsonb_build_object('ok',true,'points',score);
  else raise exception 'Invalid operation' using errcode='22023';
  end if;
  return '{"ok":true}'::jsonb;
end;
$$;

revoke all on function private.company_task_completion() from public,anon,authenticated,service_role;
revoke all on function private.company_ranking_score(jsonb,jsonb,jsonb) from public,anon,service_role;
revoke all on function private.company_metric_config(jsonb,integer,integer) from public,anon,service_role;
grant execute on function private.company_ranking_score(jsonb,jsonb,jsonb), private.company_metric_config(jsonb,integer,integer) to authenticated;
revoke all on function public.company_arcade_snapshot(uuid,text), public.company_arcade_command(uuid,jsonb) from public,anon,service_role;
grant execute on function public.company_arcade_snapshot(uuid,text), public.company_arcade_command(uuid,jsonb) to authenticated;
comment on function public.company_arcade_snapshot(uuid,text) is 'BoomBigNose ERP ranking v1: current members, Bangkok periods, cap-normalized weights; privacy filtered in SQL.';
comment on function public.company_arcade_command(uuid,jsonb) is 'Authenticated human UI command. Server scores, one daily quiz, ten attempts per other game, 200 total points/day. Administrator must isolate API/AI credentials from command EXECUTE.';
