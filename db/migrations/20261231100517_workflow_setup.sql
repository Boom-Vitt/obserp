-- Workflow setup (docs/plans/workflow-engine-spec.md, ticket B): draft, test, publish, pause, live view and measures.
--
-- * A draft is checked twice. private.workflow_shape_ok refuses to store anything outside the closed format;
--   private.workflow_problems lists what still blocks publishing.
-- * Locked steps are compared with private.workflow_templates() for every combination of facts, because a step that is
--   not needed is skipped at once and then holds nothing back.
-- * Every save gives the draft a new id, so a save, test or publish that names an older id is refused.
-- * Callers run in REPEATABLE READ: save, publish and pause write the definition row first, so two of them collide
--   (40001, retried by the server) instead of acting on an old copy.

create index work_item_events_at on public.work_item_events(org_id,at);

-- ── Permission ──────────────────────────────────────────────────────────────
-- Any one of the actions is enough.
create function private.workflow_caller(p_org uuid,variadic p_actions text[]) returns uuid
language plpgsql stable security definer set search_path='' as $$
begin
  if private.session_assurance_allowed() and exists(select 1 from unnest(p_actions) a where private.has_module_action(p_org,'workflows',a)) then return auth.uid(); end if;
  raise exception 'work_forbidden' using errcode='42501';
end $$;
-- Where the owner lets IT make staff accounts, IT chose their workspace roles too, and one that may publish made it the
-- second person for its own edits. It now gives only those whose every right it holds itself.
do $$
declare body text:=pg_get_functiondef('public.manage_org_member(uuid,uuid,jsonb,text,text,timestamptz)'::regprocedure);
  was constant text:=$m$   if ar<>'owner' and (base in ('admin','owner') or keys && array['owner','admin','technology_ops']) then raise insufficient_privilege; end if;
$m$;
begin
  if length(body)-length(replace(body,was,''))<>length(was) then raise exception 'manage_org_member changed: expected one "%"',was; end if;
  execute replace(body,was,was||$m$   if ar='technology_ops' and exists(select from public.roles r join public.role_permissions p on p.role_key=r.key where r.org_id=o and r.key=any(keys)
      and not exists(select from public.user_roles h join public.role_permissions q on q.role_key=h.role_key where h.org_id=o and h.user_id=actor and q.permission_key=p.permission_key))
      then raise insufficient_privilege; end if;
$m$);
end $$;

-- ── The closed format ───────────────────────────────────────────────────────
create function private.workflow_has_keys(p jsonb,p_required text[],p_optional text default null) returns boolean
language sql immutable set search_path='' as $$
  select case when jsonb_typeof(p)='object' then p ?& p_required and p-(p_required||p_optional)='{}' else false end
$$;
-- Text people read: no markup, addresses, control characters or hidden direction changes. Empty is a listed problem.
create function private.workflow_name_ok(p jsonb) returns boolean
language sql immutable set search_path='' as $$
  select coalesce(jsonb_typeof(p)='string' and length(p#>>'{}')<=120 and p#>>'{}' !~*
    '[<>\u0001-\u001f\u007f-\u009f\u202a-\u202e\u2066-\u2069]|&#|\]\(|//|www\.|(javascript|vbscript|data|mailto):[^ ]|[a-z0-9]\.(com|net|org|info|io|app|th)([^a-z0-9]|$)',false)
$$;
create function private.workflow_key_ok(p jsonb) returns boolean
language sql immutable set search_path='' as $$
  select coalesce(jsonb_typeof(p)='string' and p#>>'{}' ~ '^[a-z][a-z0-9_]{0,39}$',false)
$$;
-- A list of at most p_max {key, name_th, name_en, goto?} with different keys.
create function private.workflow_named_ok(p jsonb,p_max integer,p_optional text default null) returns boolean
language plpgsql immutable set search_path='' as $$
begin
  if jsonb_typeof(p) is distinct from 'array' then return false; end if;
  return jsonb_array_length(p)<=p_max
    and not exists(select 1 from jsonb_array_elements(p) x where not private.workflow_has_keys(x,array['key','name_th','name_en'],p_optional)
      or not private.workflow_key_ok(x->'key') or not private.workflow_name_ok(x->'name_th') or not private.workflow_name_ok(x->'name_en')
      or (x ? 'goto' and not private.workflow_key_ok(x->'goto')))
    and (select count(distinct x->>'key')=count(*) from jsonb_array_elements(p) x);
end $$;
-- The trigger belongs to the built-in workflow: a discharge that listened for expense claims would take them over.
create function private.workflow_shape_ok(p_key text,p_definition jsonb) returns boolean
language plpgsql immutable set search_path='' as $$
declare s jsonb; started text;
  whole constant text:='^[1-9][0-9]{0,5}$';
begin
  select definition->>'trigger' into started from private.workflow_templates() where key=p_key;
  if not private.workflow_has_keys(p_definition,array['trigger','facts','steps']) or octet_length(p_definition::text)>65536
    or p_definition->'trigger' is distinct from to_jsonb(started) or jsonb_typeof(p_definition->'steps')<>'array'
    -- Nobody answers a question when the case starts by itself.
    or not private.workflow_named_ok(p_definition->'facts',case when started='manual' then 3 else 0 end) then return false; end if;
  if jsonb_array_length(p_definition->'steps')>40 then return false; end if;
  for s in select value from jsonb_array_elements(p_definition->'steps') loop
    if not private.workflow_has_keys(s,array['key','block','name_th','name_en','role','assignee','after','when','minutes','escalate_role',
        'place','outcomes','max_rounds','locked','skill'],'recheck_of')
      or (s ? 'recheck_of' and not private.workflow_key_ok(s->'recheck_of'))
      or not private.workflow_key_ok(s->'key') or not private.workflow_name_ok(s->'name_th') or not private.workflow_name_ok(s->'name_en')
      or s->'block' not in ('"task"','"notify"') or s->'place' not in ('"obserp"','"his"') or s->'locked' not in ('true','false')
      or s->'assignee' not in ('null','"expense_manager"') or s->'skill' not in ('null','"insurer_letter"','"bill_check"')
      or exists(select 1 from unnest(array[s->'role',s->'escalate_role']) r where r<>'null' and (jsonb_typeof(r)<>'string' or r#>>'{}' !~ '^[a-z][a-z0-9_]{0,63}$'))
      or exists(select 1 from unnest(array[s->'minutes',s->'max_rounds']) m where m<>'null' and (jsonb_typeof(m)<>'number' or m#>>'{}' !~ whole))
      or (s->'when'<>'null' and not (private.workflow_has_keys(s->'when',array['fact','is']) and private.workflow_key_ok(s->'when'->'fact')
        and s->'when'->'is' in ('true','false')))
      or not private.workflow_named_ok(s->'outcomes',20,'goto') or jsonb_typeof(s->'after')<>'array' then return false; end if;
    if jsonb_array_length(s->'after')>40 or exists(select 1 from jsonb_array_elements(s->'after') a where not private.workflow_key_ok(a))
      or (select count(distinct a)<>count(*) from jsonb_array_elements(s->'after') a) then return false; end if;
  end loop;
  return (select count(distinct x->>'key')=count(*) from jsonb_array_elements(p_definition->'steps') x);
end $$;

-- ── Problems that block publishing ──────────────────────────────────────────
-- Every combination of answers to the facts; one empty combination when there are none.
create function private.workflow_fact_sets(p_definition jsonb) returns table(n bigint,facts jsonb)
language sql immutable set search_path='' as $$
  with recursive f as (select value->>'key' as key,ordinality as n from jsonb_array_elements(p_definition->'facts') with ordinality),
  sets(size,facts) as (select 0::bigint,'{}'::jsonb
    union all select s.size+1,s.facts||jsonb_build_object(f.key,answer) from sets s join f on f.n=s.size+1 cross join (values(true),(false)) a(answer))
  select row_number() over(order by s.facts desc),s.facts from sets s where s.size=(select count(*) from f)
$$;
-- Each step with every step that must finish before it. With facts, only steps needed for them count, as in the engine:
-- a skipped step waits for nothing. Without facts, every link counts. A step in a circle comes before itself.
create function private.workflow_before(p_steps jsonb,p_facts jsonb default null) returns table(step text,earlier text)
language sql immutable set search_path='' as $$
  with recursive s as (select x->>'key' as key,x->'after' as after from jsonb_array_elements(p_steps) x
    where p_facts is null or private.workflow_runs(p_steps,x,p_facts)),
  link as (select s.key,a.key as after from s cross join jsonb_array_elements_text(s.after) a(key) join s e on e.key=a.key),
  up as (select key,after from link union select up.key,link.after from up join link on link.key=up.after)
  select key,after from up
$$;
create function private.workflow_problems(p_org uuid,p_key text,p_definition jsonb) returns jsonb
language sql stable security definer set search_path='' as $$
  with s as (select value as s,value->>'key' as key,ordinality as n from jsonb_array_elements(p_definition->'steps') with ordinality),
  o as (select s.key,o from s cross join jsonb_array_elements(s.s->'outcomes') o),
  template as (select definition->'steps' as steps,definition->'facts' as facts from private.workflow_templates() where key=p_key),
  locked as (select x as s,x->>'key' as key from template cross join jsonb_array_elements(steps) x where x->'locked'='true'),
  sets as materialized (select facts from private.workflow_fact_sets(p_definition)),
  links as materialized (select * from private.workflow_before(p_definition->'steps')),
  active as materialized (select sets.facts,s.key from sets cross join s where private.workflow_runs(p_definition->'steps',s.s,sets.facts)),
  -- What each locked step waits for now, per combination of facts.
  holds as materialized (select sets.facts,b.* from sets cross join private.workflow_before(p_definition->'steps',sets.facts) b),
  found(code,step) as (
    select 'no_steps',null where not exists(select 1 from s)
    union select 'missing_name',key from s where btrim(s->>'name_th')='' or btrim(s->>'name_en')=''
    union select 'missing_name',key from o where btrim(o->>'name_th')='' or btrim(o->>'name_en')=''
    union select 'missing_name',null from jsonb_array_elements(p_definition->'facts') f where btrim(f->>'name_th')='' or btrim(f->>'name_en')=''
    -- A person named by the case exists only where the built-in step has one; anywhere else nobody could do the work.
    union select 'missing_role',key from s where case when s->>'assignee' is null then s->>'role' is null
      else not exists(select 1 from template t cross join jsonb_array_elements(t.steps) x where x->>'key'=s.key and x->'assignee'=s.s->'assignee') end
    union select 'unknown_role',key from s cross join unnest(array[s->>'role',s->>'escalate_role']) r
      where r is not null and not exists(select 1 from public.roles where key=r and (org_id is null or org_id=p_org))
    union select 'missing_minutes',key from s where s->>'block'='task' and s->>'minutes' is null
    union select 'missing_escalation',key from s where s->>'block'='task' and s->>'escalate_role' is null
    union select 'unknown_step',s.key from s cross join jsonb_array_elements_text(s.s->'after') a(key) where not exists(select 1 from s e where e.key=a.key)
    union select 'cycle',step from links where step=earlier
    union select 'unknown_fact',key from s where s->'when'<>'null' and not (select bool_or(facts ? (s->'when'->>'fact')) from sets)
    union select 'bad_goto',key from o where o ? 'goto' and (o->>'goto'=key or not exists(select 1 from links l where l.step=o.key and l.earlier=o->>'goto'))
    -- A finished task after release prevents reversing release, and cannot itself be reversed once the patient has left.
    union select 'after_release',s.key from s join links l on l.step=s.key where l.earlier='release' and s.s->>'block'='task'
    -- A return replaces every descendant, even through skipped steps. Each external action must still be waiting
    -- for the decision, except when the insurer has replied to a submission and asks for another one.
    union select 'bad_goto',b.key from o b join active a on a.key=b.key join active e on e.facts=a.facts
      where b.o ? 'goto' and e.key in ('send','collect','release')
        and (e.key=b.o->>'goto' or exists(select 1 from links l where l.step=e.key and l.earlier=b.o->>'goto'))
        and not exists(select 1 from holds h where h.facts=a.facts and h.step=e.key and h.earlier=b.key)
        and not (p_key='discharge' and e.key='send' and b.key='record_reply' and b.o->>'key'='more_info' and b.o->>'goto'='check_pack'
          and exists(select 1 from holds h where h.facts=a.facts and h.step=b.key and h.earlier=e.key))
    -- A recheck is a role's task with two results, about another role's task that it always waits for.
    union select 'bad_recheck',r.key from s r left join s c on c.key=r.s->>'recheck_of' where r.s ? 'recheck_of' and (c.key is null
      or r.s->>'block'<>'task' or c.s->>'block'<>'task' or r.s->'assignee'<>'null' or c.s->'assignee'<>'null' or c.s ? 'recheck_of'
      or (select jsonb_object_agg(x->>'key',x->'goto') from jsonb_array_elements(r.s->'outcomes') x)
        is distinct from jsonb_build_object('correct',null,'send_back',c.key)
      or exists(select 1 from sets where private.workflow_runs(p_definition->'steps',r.s,sets.facts)
        and not exists(select 1 from holds h where h.facts=sets.facts and h.step=r.key and h.earlier=c.key)))
    -- Taking work shows its case number: never to the IT and AI team, who choose these roles, nor to everyone.
    union select 'open_role',key from s where s->>'role' in ('technology_ops','member') or s->>'escalate_role' in ('technology_ops','member')
    -- Work nobody can finish, and an answer that leaves nothing to do.
    union select 'fact_dead_end',key from s where s->>'block'='task' and not exists(select 1 from o where o.key=s.key and not o ? 'goto')
    union select 'fact_dead_end',null from sets where exists(select 1 from s)
      and not exists(select 1 from s where s->>'block'='task' and private.workflow_runs(p_definition->'steps',s,facts))
    -- Locked steps stay as the template has them, and only the template locks a step.
    union select 'locked_changed',l.key from locked l left join s on s.key=l.key where s.key is null or s.s->'locked'<>'true'
      or s.s->'block'<>l.s->'block' or s.s->'assignee'<>l.s->'assignee' or s.s->'when'<>l.s->'when' or s.s->'outcomes'<>l.s->'outcomes'
      or s.s->'recheck_of' is distinct from l.s->'recheck_of'
    union select 'locked_changed',s.key from s where s->'locked'='true' and not exists(select 1 from locked l where l.key=s.key)
    -- The question behind a locked condition, so "Insured" cannot become "Self-pay".
    union select 'locked_changed',l.key from locked l cross join template cross join jsonb_array_elements(template.facts) f
      where f->>'key'=l.s->'when'->>'fact' and exists(select 1 from jsonb_array_elements(p_definition->'facts') x where x->>'key'=f->>'key' and x<>f)
    -- A locked step still waits for the locked steps before it, whatever stands between them.
    union select 'locked_changed',b.step from sets cross join template cross join private.workflow_before(template.steps,sets.facts) b
      where exists(select 1 from locked where key=b.step) and exists(select 1 from locked where key=b.earlier)
        and not exists(select 1 from holds h where h.facts=sets.facts and h.step=b.step and h.earlier=b.earlier)
  )
  select coalesce(jsonb_agg(jsonb_build_object('code',f.code,'step',f.step) order by s.n nulls first,f.step,f.code),'[]') from found f left join s on s.key=f.step
$$;

-- ── Answers ─────────────────────────────────────────────────────────────────
create function private.workflow_row(p_org uuid,p_key text) returns jsonb
language sql stable security definer set search_path='' as $$
  select jsonb_build_object('key',d.key,'name_th',d.name_th,'name_en',d.name_en,
    'live_version',(select version from public.workflow_versions where org_id=d.org_id and id=d.live_version_id),
    'draft_version',(select version from public.workflow_versions where org_id=d.org_id and key=d.key and status='draft'),'paused',d.paused,'paused_reason',d.paused_reason,
    'cases_open',(select count(*) from public.workflow_cases where org_id=d.org_id and key=d.key and status='open' and not is_test))
  from public.workflow_definitions d where d.org_id=p_org and d.key=p_key
$$;
-- The draft, or the live version when there is no draft.
create function private.workflow_current(p_org uuid,p_key text) returns public.workflow_versions
language sql stable security definer set search_path='' as $$
  select v.* from public.workflow_definitions d join public.workflow_versions v on v.org_id=d.org_id and v.key=d.key
    and (v.status='draft' or v.id=d.live_version_id)
  where d.org_id=p_org and d.key=p_key order by v.status='draft' desc limit 1
$$;
-- How many people may still publish a draft: 0 means that it has to be discarded (public.discard_workflow_draft).
create function private.workflow_publishers(p_org uuid,p_editors uuid[]) returns bigint
language sql stable security definer set search_path='' as $$
  select count(distinct m.user_id) from public.memberships m join public.user_roles u on u.org_id=m.org_id and u.user_id=m.user_id
    join public.role_permissions p on p.role_key=u.role_key and p.permission_key='workflows:approve'
  where m.org_id=p_org and m.deactivated_at is null and m.user_id<>all(p_editors)
$$;
create function private.workflow_draft_json(p_org uuid,p_key text) returns jsonb
language sql stable security definer set search_path='' as $$
  select jsonb_build_object('version_id',v.id,'version',v.version,'status',v.status,'definition',v.definition,
    'problems',private.workflow_problems(p_org,p_key,v.definition),'tested_at',v.tested_at,'editors',to_jsonb(v.editors),
    'publishers',private.workflow_publishers(p_org,v.editors),'updated_at',v.updated_at,
    'updated_by',(select nullif(btrim(full_name),'') from public.profiles where id=v.updated_by),
    'live',(select l.definition from public.workflow_definitions d join public.workflow_versions l on l.org_id=d.org_id and l.id=d.live_version_id
      where d.org_id=p_org and d.key=p_key))
  from private.workflow_current(p_org,p_key) v where v.id is not null
$$;
create function private.workflow_lock(p_org uuid,p_key text) returns public.workflow_definitions
language plpgsql security definer set search_path='' as $$
declare d public.workflow_definitions;
begin
  update public.workflow_definitions set paused=paused where org_id=p_org and key=p_key returning * into d;
  if not found then raise exception 'work_not_found' using errcode='P0002'; end if;
  return d;
end $$;
create function private.workflow_audit(p_org uuid,p_actor uuid,p_version uuid,p_action text,p_summary text,p_key text) returns void
language sql security definer set search_path='' as $$
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org,p_actor,'workflow',p_version,p_action,p_summary,jsonb_build_object('key',p_key,
      'version',(select version from public.workflow_versions where org_id=p_org and id=p_version)))
$$;

-- ── Setup, draft and pause ──────────────────────────────────────────────────
create function public.workflow_setup(p_org_id uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
begin
  perform private.workflow_caller(p_org_id,'access');
  perform private.workflow_ensure(p_org_id);
  return (select jsonb_build_object('workflows',coalesce(jsonb_agg(private.workflow_row(p_org_id,key) order by name_en,key),'[]'))
    from public.workflow_definitions where org_id=p_org_id);
end $$;

create function public.workflow_draft(p_org_id uuid,p_key text) returns jsonb
language plpgsql security definer set search_path='' as $$
declare answer jsonb;
begin
  perform private.workflow_caller(p_org_id,'access');
  perform private.workflow_ensure(p_org_id);
  answer:=private.workflow_draft_json(p_org_id,p_key);
  if answer is null then raise exception 'work_not_found' using errcode='P0002'; end if;
  return answer;
end $$;

create function public.save_workflow_draft(p_org_id uuid,p_key text,p_definition jsonb,p_base_version_id uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare me uuid:=private.workflow_caller(p_org_id,'edit'); v public.workflow_versions; saved uuid:=gen_random_uuid();
begin
  perform private.workflow_ensure(p_org_id);
  perform private.workflow_lock(p_org_id,p_key);
  v:=private.workflow_current(p_org_id,p_key);
  if v.id is distinct from p_base_version_id then raise exception 'draft_changed' using errcode='55000'; end if;
  if not coalesce(private.workflow_shape_ok(p_key,p_definition),false) then raise exception 'invalid_definition' using errcode='22023'; end if;
  if v.status='draft' then
    update public.workflow_versions set id=saved,definition=p_definition,updated_at=now(),updated_by=me,tested_at=null,tested_by=null,
      editors=case when me=any(editors) then editors else editors||me end where id=v.id;
  else
    insert into public.workflow_versions(id,org_id,key,version,definition,editors,updated_by)
      select saved,p_org_id,p_key,max(version)+1,p_definition,array[me],me from public.workflow_versions where org_id=p_org_id and key=p_key;
  end if;
  perform private.workflow_audit(p_org_id,me,saved,'draft_saved','Workflow draft saved',p_key);
  return private.workflow_draft_json(p_org_id,p_key);
end $$;

-- The way out when everyone who may publish has edited a draft: it ends unpublished, and the next one starts from the live version, or
-- from the built-in steps when nothing is live, with no editors. Nobody's change goes live, so it needs no second person.
create function public.discard_workflow_draft(p_org_id uuid,p_version_id uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare me uuid:=private.workflow_caller(p_org_id,'edit','approve'); wanted text; v public.workflow_versions; d public.workflow_definitions;
begin
  select key into wanted from public.workflow_versions where org_id=p_org_id and id=p_version_id;
  if not found then raise exception 'draft_changed' using errcode='55000'; end if;
  d:=private.workflow_lock(p_org_id,wanted);
  v:=private.workflow_current(p_org_id,wanted);
  if v.id is distinct from p_version_id or v.status<>'draft' then raise exception 'draft_changed' using errcode='55000'; end if;
  update public.workflow_versions set status='retired' where id=v.id;
  if d.live_version_id is null then
    insert into public.workflow_versions(org_id,key,version,definition) select p_org_id,wanted,v.version+1,definition from private.workflow_templates() where key=wanted;
  end if;
  perform private.workflow_audit(p_org_id,me,v.id,'draft_discarded','Workflow draft discarded',wanted);
  return private.workflow_draft_json(p_org_id,wanted);
end $$;

create function public.pause_workflow(p_org_id uuid,p_key text,p_paused boolean,p_reason text default null) returns jsonb
language plpgsql security definer set search_path='' as $$
declare me uuid:=private.workflow_caller(p_org_id,'edit','approve'); d public.workflow_definitions;
begin
  if p_reason not in ('system_down','wrong_steps','other') then raise exception 'invalid_reason' using errcode='22023'; end if;
  perform private.workflow_ensure(p_org_id);
  d:=private.workflow_lock(p_org_id,p_key);
  if d.paused<>p_paused then
    update public.workflow_definitions set paused=p_paused,paused_by=case when p_paused then me end,paused_at=case when p_paused then now() end,paused_reason=case when p_paused then p_reason end
      where org_id=p_org_id and key=p_key;
    perform private.workflow_audit(p_org_id,me,d.live_version_id,case when p_paused then 'paused' else 'resumed' end,
      case when p_paused then 'Workflow paused' else 'Workflow resumed' end,p_key);
  end if;
  return private.workflow_row(p_org_id,p_key);
end $$;

-- ── Test ────────────────────────────────────────────────────────────────────
-- One made-up case on the real engine. The clock jumps from deadline to deadline: everyone finishes exactly on time,
-- and each result that sends work back is used once. Work nobody can finish runs late. All of it is rolled back.
-- shortcut: ten send-backs per run, or 40 steps that all send work back outlast the server's 15 s statement limit;
-- test the rest in more runs if a real workflow ever has more.
create function private.workflow_simulate(p_org uuid,p_version uuid,p_facts jsonb,p_actor uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare start constant timestamptz:=now(); clock timestamptz:=now(); run uuid; w record; result jsonb; sent_back integer:=0;
begin
  run:=private.workflow_open(p_org,p_version,null,'TEST',p_facts,'test:'||gen_random_uuid(),p_actor,clock,p_test=>true);
  loop
    select i.id,i.due_at,pick.* into w from public.work_items i
      cross join lateral (select o->>'key' as outcome,o ? 'goto' as back from jsonb_array_elements(private.workflow_step(run,i.step_key)->'outcomes') with ordinality x(o,n)
        where not o ? 'goto' or sent_back<10 and not exists(select 1 from public.work_items b where b.case_id=run and b.step_key=i.step_key and b.outcome=o->>'key')
        order by o ? 'goto' desc,n limit 1) pick
      where i.case_id=run and i.status='queued' order by i.due_at nulls first,i.step_key limit 1;
    exit when not found;
    clock:=greatest(clock,w.due_at);
    sent_back:=sent_back+w.back::integer;
    -- Finished by nobody: a recheck in a test assumes a second person.
    perform private.work_complete(w.id,w.outcome,null,clock);
  end loop;
  select greatest(clock,max(due_at)) into clock from public.work_items where case_id=run and status='queued';
  perform private.work_alert_late(clock,run);
  select jsonb_build_object('facts',p_facts,
    'finished',(select status='done' from public.workflow_cases where id=run) and coalesce(bool_or(i.status='done'),false),
    'timeline',coalesce(jsonb_agg(jsonb_build_object('step',i.step_key,'role',coalesce(i.role_key,s.step->>'role'),
      'at_minute',round(extract(epoch from i.created_at-start)/60),'due_minute',round(extract(epoch from i.due_at-start)/60),
      'state',case when i.status='queued' and i.alerted_at is not null then 'late' else i.status end) order by i.created_at,s.n,i.round),'[]'))
    into result
    from public.work_items i join public.workflow_versions v on v.id=p_version
    cross join lateral (select x.step,x.n from jsonb_array_elements(v.definition->'steps') with ordinality x(step,n) where x.step->>'key'=i.step_key) s
    where i.case_id=run;
  raise exception using errcode='WFEND',message='test run rolled back';
exception when sqlstate 'WFEND' then return result;
end $$;

create function public.test_workflow(p_org_id uuid,p_version_id uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare me uuid:=private.workflow_caller(p_org_id,'edit'); v public.workflow_versions; runs jsonb; passed boolean;
begin
  select c.* into v from public.workflow_versions x cross join private.workflow_current(x.org_id,x.key) c where x.org_id=p_org_id and x.id=p_version_id;
  if v.id is distinct from p_version_id then raise exception 'draft_changed' using errcode='55000'; end if;
  select jsonb_agg(private.workflow_simulate(p_org_id,v.id,f.facts,me) order by f.n) into runs from private.workflow_fact_sets(v.definition) f;
  passed:=not exists(select 1 from jsonb_array_elements(runs) r where r->'finished'<>'true');
  if v.status='draft' then
    -- No activity row: a test leaves nothing but its own mark on the draft.
    update public.workflow_versions set tested_at=case when passed then now() end,tested_by=case when passed then me end where id=v.id;
    if not found then raise exception 'draft_changed' using errcode='55000'; end if;
  end if;
  return jsonb_build_object('ok',passed,'runs',runs);
end $$;

-- ── Publish ─────────────────────────────────────────────────────────────────
create function public.publish_workflow(p_org_id uuid,p_version_id uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare me uuid:=private.workflow_caller(p_org_id,'approve'); wanted text; v public.workflow_versions;
begin
  select key into wanted from public.workflow_versions where org_id=p_org_id and id=p_version_id;
  if not found then raise exception 'draft_changed' using errcode='55000'; end if;
  perform private.workflow_lock(p_org_id,wanted);
  v:=private.workflow_current(p_org_id,wanted);
  if v.id is distinct from p_version_id or v.status<>'draft' then raise exception 'draft_changed' using errcode='55000'; end if;
  if me=any(v.editors) then raise exception 'own_change' using errcode='22023'; end if;
  if not private.workflow_shape_ok(wanted,v.definition) or private.workflow_problems(p_org_id,wanted,v.definition)<>'[]' then
    raise exception 'workflow_incomplete' using errcode='22023';
  end if;
  if v.tested_at is null then raise exception 'workflow_untested' using errcode='22023'; end if;
  update public.workflow_versions set status='retired' where org_id=p_org_id and key=wanted and status='published';
  update public.workflow_versions set status='published',published_by=me,published_at=now() where id=v.id;
  update public.workflow_definitions set live_version_id=v.id where org_id=p_org_id and key=wanted;
  perform private.workflow_audit(p_org_id,me,v.id,'published','Workflow version published',wanted);
  return private.workflow_draft_json(p_org_id,wanted);
end $$;

-- ── Live view and measures: read only, no reference and no person's name ────
create function public.workflow_live(p_org_id uuid,p_key text) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare me uuid:=private.workflow_caller(p_org_id,'access'); v public.workflow_versions;
begin
  select l.* into v from public.workflow_definitions d cross join private.workflow_current(d.org_id,d.key) c
    join public.workflow_versions l on l.org_id=d.org_id and l.id=coalesce(d.live_version_id,c.id) where d.org_id=p_org_id and d.key=p_key;
  if v.id is null then raise exception 'work_not_found' using errcode='P0002'; end if;
  return (with open as materialized (select i as item,i.step_key,i.status,i.created_at,i.due_at,i.triage,i.problem_reason,coalesce(i.due_at<=now(),false) as late
      from public.workflow_cases c join public.work_items i on i.org_id=c.org_id and i.case_id=c.id and i.status in ('queued','taken')
      where c.org_id=p_org_id and c.key=p_key and c.status='open' and not c.is_test),
    -- Work of an older version may be at a step the live version no longer has.
    steps as (select key,min(n) as n from (select x->>'key' as key,n from jsonb_array_elements(v.definition->'steps') with ordinality s(x,n)
      union all select step_key,null from open) k group by key)
    select jsonb_build_object(
      'cases_open',(select count(*) from public.workflow_cases where org_id=p_org_id and key=p_key and status='open' and not is_test),
      'steps',(select coalesce(jsonb_agg(jsonb_build_object('key',s.key,'queued',t.queued,'taken',t.taken,'late',t.late,'triage',t.triage,
          'problem',t.problem,'oldest_at',t.oldest) order by s.n nulls last,s.key),'[]')
        from steps s cross join lateral (select count(*) filter(where status='queued') as queued,count(*) filter(where status='taken') as taken,
          count(*) filter(where late) as late,count(*) filter(where triage) as triage,count(problem_reason) as problem,min(created_at) as oldest
          from open where step_key=s.key) t),
      'stuck',(select coalesce(jsonb_agg((private.work_item_json(q.item,me)-array['reference','case_id','can_pass','attempt'])||'{"assignee_name":null,"link":null}'
          order by q.triage desc,q.due_at,q.created_at),'[]')
        from (select * from open where late or triage or problem_reason is not null order by triage desc,due_at,created_at limit 200) q)));
end $$;

-- Every number comes from recorded state changes. Days are Bangkok days, both included; an item counts on the day it was
-- finished. Waiting is all the time in a queue, touch is all the time in someone's hands. A cancelled case is only counted.
create function public.workflow_metrics(p_org_id uuid,p_key text,p_from date,p_to date) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare v public.workflow_versions;
  since constant timestamptz:=p_from::timestamp at time zone 'Asia/Bangkok'; until constant timestamptz:=(p_to+1)::timestamp at time zone 'Asia/Bangkok';
begin
  perform private.workflow_caller(p_org_id,'access');
  select l.* into v from public.workflow_definitions d cross join private.workflow_current(d.org_id,d.key) c
    join public.workflow_versions l on l.org_id=d.org_id and l.id=coalesce(d.live_version_id,c.id) where d.org_id=p_org_id and d.key=p_key;
  if v.id is null then raise exception 'work_not_found' using errcode='P0002'; end if;
  return (with hit as materialized (select e.work_item_id,e.kind,e.from_status,i.step_key,
        -- Where the work came back to: the step a result sent it to, or the team a problem was returned to.
        case when e.kind='done' then e.detail->>'goto' when e.kind='returned' then i.step_key end as back_to
      from public.work_item_events e join public.work_items i on i.org_id=e.org_id and i.id=e.work_item_id
      join public.workflow_cases c on c.org_id=i.org_id and c.id=i.case_id and c.key=p_key and not c.is_test and c.status<>'cancelled'
      where e.org_id=p_org_id and e.at>=since and e.at<until
        -- A Done that was undone does not count, only the last one; nor does the work it had started.
        and i.status<>'withdrawn' and (e.kind<>'done' or (i.status='done' and not exists(select 1 from public.work_item_events l where l.org_id=e.org_id and l.work_item_id=e.work_item_id and l.kind='done' and l.seq>e.seq)))),
    -- A notice is done the moment it is sent (no earlier status), so it is not a sample.
    span as (select h.work_item_id,h.step_key,e.to_status,
        lead(e.at) over(partition by e.work_item_id order by e.seq)-e.at as lasted
      from hit h join public.work_item_events e on e.org_id=p_org_id and e.work_item_id=h.work_item_id where h.kind='done' and h.from_status is not null),
    item as (select step_key,extract(epoch from sum(lasted) filter(where to_status='queued'))/60 as wait,
        extract(epoch from sum(lasted) filter(where to_status='taken'))/60 as touch from span group by work_item_id,step_key),
    sample as (select step_key as key,count(*) as n,percentile_cont(0.5) within group(order by wait) as wait,
        percentile_cont(0.5) within group(order by touch) as touch from item group by step_key),
    counted as (select key,count(*) filter(where what='back') as returned,count(*) filter(where what='late') as late
      from (select back_to as key,'back' as what from hit where back_to is not null union all select step_key,'late' from hit where kind='late') x group by key),
    steps as (select key,min(n) as n from (select x->>'key' as key,n from jsonb_array_elements(v.definition->'steps') with ordinality s(x,n) where x->>'block'='task'
      union all select key,null from sample union all select key,null from counted) k group by key),
    finished as (select extract(epoch from closed_at-opened_at)/60 as minutes from public.workflow_cases
      where org_id=p_org_id and key=p_key and status='done' and not is_test and closed_at>=since and closed_at<until)
    select jsonb_build_object('cases_done',(select count(*) from finished),
      'cases_cancelled',(select count(*) from public.workflow_cases where org_id=p_org_id and key=p_key and status='cancelled' and not is_test and closed_at>=since and closed_at<until),
      'case_minutes_median',(select round(percentile_cont(0.5) within group(order by minutes)::numeric,1) from finished),
      'steps',(select coalesce(jsonb_agg(jsonb_build_object('key',s.key,'samples',coalesce(m.n,0),'wait_minutes_median',round(m.wait::numeric,1),
          'touch_minutes_median',round(m.touch::numeric,1),'returned',coalesce(k.returned,0),'late',coalesce(k.late,0)) order by s.n nulls last,s.key),'[]')
        from steps s left join sample m on m.key=s.key left join counted k on k.key=s.key)));
end $$;

-- ── Grants ──────────────────────────────────────────────────────────────────
do $$ declare f regprocedure; begin
  for f in select p.oid::regprocedure from pg_proc p where p.pronamespace='private'::regnamespace and p.proname in (
    'workflow_caller','workflow_has_keys','workflow_name_ok','workflow_key_ok','workflow_named_ok','workflow_shape_ok','workflow_fact_sets',
    'workflow_before','workflow_problems','workflow_row','workflow_current','workflow_draft_json','workflow_publishers','workflow_lock','workflow_audit','workflow_simulate') loop
    execute format('revoke all on function %s from public,anon,authenticated,service_role',f);
  end loop;
  for f in select p.oid::regprocedure from pg_proc p where p.pronamespace='public'::regnamespace and p.proname in (
    'workflow_setup','workflow_draft','save_workflow_draft','test_workflow','publish_workflow','discard_workflow_draft','pause_workflow','workflow_live','workflow_metrics') loop
    execute format('revoke all on function %s from public,anon,authenticated,service_role',f);
    execute format('grant execute on function %s to authenticated',f);
  end loop;
end $$;
notify pgrst,'reload schema';
