-- Development-only clinic courses. No real patient data until the owner decision in #250.
create table public.clinic_course_packages (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null,
  patient_id uuid not null,
  name text not null check(length(btrim(name)) between 1 and 120),
  sessions integer not null check(sessions between 1 and 100),
  used integer not null default 0 check(used>=0 and used<=sessions),
  total_satang bigint not null check(total_satang between sessions and 9007199254740991),
  recognized_satang bigint not null default 0,
  expires_on date not null check(isfinite(expires_on)),
  transferable boolean not null,
  payment_account text not null check(payment_account in ('1110','1120')),
  created_at timestamptz not null default now(),
  primary key(org_id,id),
  foreign key(org_id,patient_id) references public.clinic_patients(org_id,id),
  check(recognized_satang=floor(total_satang::numeric*used/sessions)::bigint)
);
create index clinic_course_packages_patient_idx on public.clinic_course_packages(org_id,patient_id);

create table public.clinic_course_events (
  org_id uuid not null,
  id uuid not null,
  package_id uuid not null,
  session_no integer not null check(session_no between 0 and 100),
  event_date date not null default (now() at time zone 'Asia/Bangkok')::date check(isfinite(event_date)),
  amount_satang bigint not null check(amount_satang between 1 and 9007199254740991),
  entry_id uuid,
  primary key(org_id,id),
  unique(org_id,package_id,session_no),
  foreign key(org_id,package_id) references public.clinic_course_packages(org_id,id) on delete cascade,
  foreign key(org_id,entry_id) references public.journal_entries(org_id,id)
);
create index clinic_course_events_entry_idx on public.clinic_course_events(org_id,entry_id);

do $$ declare t text; begin
  foreach t in array array['clinic_course_packages','clinic_course_events'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('create policy clinic_command_only on public.%I for all to authenticated using(false) with check(false)',t);
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()))',t);
  end loop;
end $$;

create function public.clinic_course_command(p_org uuid,p_patient uuid,p_command text,p_data jsonb default '{}')
returns jsonb language plpgsql security definer set search_path='' as $$
declare
  course public.clinic_course_packages; event public.clinic_course_events;
  target uuid; request_id uuid; recipient uuid; amount bigint; recognized bigint; journal uuid;
  result jsonb; today date:=(now() at time zone 'Asia/Bangkok')::date;
begin
  if p_command is null or p_command not in ('list','sell','consume','transfer','post')
    or p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>4000 then
    raise exception 'Invalid course command' using errcode='22023';
  end if;
  -- Reuse clinical roles, assurance, profile, consent, retention and transactional read auditing.
  perform public.clinic_patient_command(p_org,'read',jsonb_build_object('id',p_patient));
  if not private.has_any_module(p_org,array['clinic']) then
    raise exception 'Clinic access denied' using errcode='42501';
  end if;
  if p_command<>'list' then
    target:=(p_data->>'id')::uuid;
    if target is null then raise exception 'Course required' using errcode='22023'; end if;
    select * into course from public.clinic_course_packages where org_id=p_org and id=target for update;
    if p_command<>'sell' and (course.id is null or course.patient_id<>p_patient) then
      raise exception 'Course unavailable' using errcode='P0002';
    end if;
  end if;
  if p_command='sell' then
    if course.id is not null then
      if course.patient_id<>p_patient or course.name is distinct from btrim(p_data->>'name')
        or course.sessions is distinct from (p_data->>'sessions')::integer
        or course.total_satang is distinct from (p_data->>'totalSatang')::bigint
        or course.expires_on is distinct from (p_data->>'expiresOn')::date
        or course.transferable is distinct from (p_data->>'transferable')::boolean
        or course.payment_account is distinct from p_data->>'paymentAccount' then
        raise exception 'Course request already used' using errcode='23505';
      end if;
    else
      if (p_data->>'expiresOn')::date<today or not isfinite((p_data->>'expiresOn')::date)
        or (select count(*) from public.clinic_course_packages where org_id=p_org and patient_id=p_patient)>=50 then
        raise exception 'Invalid expiry or course limit reached' using errcode='22023';
      end if;
      insert into public.clinic_course_packages(org_id,id,patient_id,name,sessions,total_satang,expires_on,transferable,payment_account)
        values(p_org,target,p_patient,btrim(p_data->>'name'),(p_data->>'sessions')::integer,(p_data->>'totalSatang')::bigint,
          (p_data->>'expiresOn')::date,(p_data->>'transferable')::boolean,p_data->>'paymentAccount');
      insert into public.clinic_course_events(org_id,id,package_id,session_no,amount_satang)
        values(p_org,target,target,0,(p_data->>'totalSatang')::bigint);
    end if;
  elsif p_command='consume' then
    request_id:=(p_data->>'requestId')::uuid;
    if request_id is null then raise exception 'Session request required' using errcode='22023'; end if;
    select * into event from public.clinic_course_events where org_id=p_org and id=request_id;
    if event.id is not null then
      if event.package_id<>target or event.session_no=0 then raise exception 'Session request already used' using errcode='23505'; end if;
    else
      if course.used>=course.sessions or course.expires_on<today then
        raise exception 'No usable sessions' using errcode='23514';
      end if;
      recognized:=floor(course.total_satang::numeric*(course.used+1)/course.sessions)::bigint;
      amount:=recognized-course.recognized_satang;
      insert into public.clinic_course_events(org_id,id,package_id,session_no,amount_satang)
        values(p_org,request_id,target,course.used+1,amount);
      update public.clinic_course_packages set used=used+1,recognized_satang=recognized where org_id=p_org and id=target;
    end if;
  elsif p_command='transfer' then
    recipient:=(p_data->>'recipientId')::uuid;
    if recipient is null or recipient=p_patient or not course.transferable or course.used<>0 or course.expires_on<today then
      raise exception 'Course cannot be transferred' using errcode='23514';
    end if;
    perform public.clinic_patient_command(p_org,'read',jsonb_build_object('id',recipient));
    if (select count(*) from public.clinic_course_packages where org_id=p_org and patient_id=recipient)>=50 then
      raise exception 'Course limit reached' using errcode='22023';
    end if;
    update public.clinic_course_packages set patient_id=recipient where org_id=p_org and id=target;
  elsif p_command='post' then
    if not private.is_org_finance(p_org) or not private.has_any_module(p_org,array['finance']) then
      raise exception 'Finance access required' using errcode='42501';
    end if;
    select * into event from public.clinic_course_events where org_id=p_org and package_id=target and id=(p_data->>'eventId')::uuid for update;
    if event.id is null then raise exception 'Course event unavailable' using errcode='P0002'; end if;
    if event.entry_id is null then
      if exists(select 1 from public.clinic_course_events where org_id=p_org and package_id=target and session_no<event.session_no and entry_id is null) then
        raise exception 'Post course events in order' using errcode='22023';
      end if;
      -- Posting keeps the existing closed-period rule and contains no patient references.
      journal:=public.post_draft_journal(p_org,event.event_date,
        case when event.session_no=0 then 'Course payment deferral' else 'Course session revenue' end,
        jsonb_build_array(
          jsonb_build_object('accountCode',case when event.session_no=0 then course.payment_account else '2120' end,'debitSatang',event.amount_satang,'creditSatang',0),
          jsonb_build_object('accountCode',case when event.session_no=0 then '2120' else '4100' end,'debitSatang',0,'creditSatang',event.amount_satang)));
      update public.clinic_course_events set entry_id=journal where org_id=p_org and id=event.id;
    end if;
  end if;
  if p_command<>'list' then
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org,auth.uid(),'clinic_course',target,p_command,'Clinic course command');
  end if;
  select coalesce(jsonb_agg(item order by created_at,id),'[]') into result from (
    select c.created_at,c.id,jsonb_build_object('id',c.id,'name',c.name,'sessions',c.sessions,'used',c.used,
      'totalSatang',c.total_satang,'recognizedSatang',c.recognized_satang,'expiresOn',c.expires_on,'transferable',c.transferable,
      'events',(select coalesce(jsonb_agg(jsonb_build_object('id',e.id,'kind',case when e.session_no=0 then 'sale' else 'session' end,
        'date',e.event_date,'amountSatang',e.amount_satang,'entryId',e.entry_id) order by e.session_no),'[]')
        from public.clinic_course_events e where e.org_id=p_org and e.package_id=c.id)) item
    from public.clinic_course_packages c where c.org_id=p_org and c.patient_id=p_patient
  ) rows;
  return jsonb_build_object('courses',result,'canPost',private.is_org_finance(p_org) and private.has_any_module(p_org,array['finance']));
end $$;
revoke all on function public.clinic_course_command(uuid,uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.clinic_course_command(uuid,uuid,text,jsonb) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'health','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relname in ('clinic_course_packages','clinic_course_events');
insert into private.guardrail_table_rules values
  ('public','clinic_course_packages','server_only','{}','{}','Clinical consent-gated course commands only'),
  ('public','clinic_course_events','server_only','{}','{}','Clinical consent-gated course commands only');

-- This migration now runs after the workspace-wide SSO policy sweep (20261122150000), so its tables need that policy here.
do $$ declare t text; begin
  foreach t in array array['clinic_course_packages','clinic_course_events'] loop
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id))',t);
  end loop;
end $$;
