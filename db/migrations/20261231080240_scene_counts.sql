-- Hospital scene counts (#944, commander ruling 4c, 2026-12-08): one read-only function the scene reads, built like
-- recent_flows. Counts only, never a name, id or amount. Default deny: a value the caller may not see is absent from
-- the body, never zero. Each value is checked here against the caller's own right on its module:
-- - organisation-wide counts (meetings, exam rooms) need an unbound grant that opens the module, as in recent_flows;
--   budget use needs a finance desk, manager or approver right (an unbound role other than base staff holding
--   finance:edit or finance:approve), or an unbound owner or admin role;
-- - the caller's own counts (unread chat, chat reminders, AI conversations) use the module's own gate, as its page does;
-- - security events and the organisation's AI conversations need an unbound owner or admin role;
-- - whether today is a holiday on the HR calendar: any member.
-- Exam rooms and budgets follow the branch in view. Budget use is each department's newest fiscal year on record
-- (postings pass the year in, so there is no current-year rule), as a whole percent of the budget spent, in department
-- code order, without the codes. AI conversations are those updated today: the table keeps no start time. No schema
-- change: CRM reminders (public.reminders) have no owner, so "own reminders" are the caller's chat reminders.
create function public.scene_counts(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare
  me uuid := (select auth.uid());
  today date := (now() at time zone 'Asia/Bangkok')::date;
  day_start timestamptz := today::timestamp at time zone 'Asia/Bangkok';
  hour_start timestamptz := date_trunc('hour', now());
  modules text[]; desks text[]; admin boolean; counts jsonb;
begin
  if not private.is_org_member(p_org_id) then
    raise exception 'Scene counts access denied' using errcode='42501';
  end if;
  select coalesce(array_agg(distinct p.module) filter (where p.action='access'),'{}'),
    coalesce(array_agg(distinct p.module) filter (where p.action<>'access' and u.role_key<>'member'),'{}')
    into modules, desks
  from public.user_roles u
  join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
  join public.role_permissions v on v.role_key=u.role_key and split_part(v.permission_key,':',2) in ('access','edit','approve')
  cross join lateral (select split_part(v.permission_key,':',1) as module, split_part(v.permission_key,':',2) as action) p
  where u.org_id=p_org_id and u.user_id=me
    and not exists(select from public.staff_role_bindings b where (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key));
  admin := exists(select from public.user_roles u where u.org_id=p_org_id and u.user_id=me and u.role_key in ('owner','admin')
    and not exists(select from public.staff_role_bindings b where (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key)));

  counts := jsonb_build_object('holiday_today',
    exists(select from public.hr_leave_holidays h where h.org_id=p_org_id and h.day=today));
  if 'meetings'=any(modules) then
    -- Live is the meeting's own status; a person is in it by the meeting page's presence rule.
    counts := counts || (select jsonb_build_object(
        'meetings_today', count(*) filter (where m.scheduled_date=today and m.status<>'cancelled'),
        'meetings_live', count(*) filter (where m.status='live'))
      from public.video_meetings m where m.org_id=p_org_id and (m.scheduled_date=today or m.status='live'))
      || jsonb_build_object('meeting_people', (select count(*) from public.video_meeting_participants p
        join public.video_meetings m on m.org_id=p.org_id and m.id=p.meeting_id
        where p.org_id=p_org_id and m.status='live' and p.admission_status='admitted'
          and p.peer_session_id is not null and p.last_seen_at>now()-interval '30 seconds'));
  end if;
  if private.chat_read_allowed(p_org_id) then
    -- Unread as public.chat_overview counts it: others' messages after the caller's last read, at most 100 a channel.
    counts := counts || jsonb_build_object(
      'chat_unread', (select coalesce(sum(n.unread),0) from public.chat_channel_members cm
        cross join lateral (select count(*) as unread from (select from public.chat_messages x
          where x.org_id=cm.org_id and x.channel_id=cm.channel_id and x.created_at>cm.last_read_at
            and x.author_id is distinct from me and x.deleted_at is null limit 100) y) n
        where cm.org_id=p_org_id and cm.user_id=me),
      'reminders_today', (select count(*) from public.chat_reminders r
        where r.org_id=p_org_id and r.user_id=me and r.remind_at>=day_start and r.remind_at<day_start+interval '1 day'));
  end if;
  if admin then
    counts := counts || jsonb_build_object(
      'security_events_24h', (select count(*) from public.security_events e
        where e.org_id=p_org_id and e.created_at>=now()-interval '24 hours'),
      'ai_conversations_today_org', (select count(*) from public.agent_conversations c
        where c.org_id=p_org_id and c.updated_at>=day_start));
  end if;
  if 'clinic'=any(modules) then
    counts := counts || (select jsonb_build_object('exam_rooms', count(*),
        'exam_rooms_booked', count(*) filter (where exists(select from public.clinic_appointments a
          where a.org_id=r.org_id and a.room_id=r.id and a.status='booked'
            and a.starts_at<hour_start+interval '1 hour' and a.ends_at>hour_start)))
      from public.clinic_rooms r where r.org_id=p_org_id and r.active and private.in_viewed_branch(p_org_id,r.site_code));
  end if;
  if 'assistant:access'=any(public.my_permissions(p_org_id)) then
    counts := counts || jsonb_build_object('ai_conversations_today', (select count(*) from public.agent_conversations c
      where c.org_id=p_org_id and c.user_id=me and c.updated_at>=day_start));
  end if;
  if admin or 'finance'=any(desks) then
    counts := counts || jsonb_build_object('budget_use', (select coalesce(jsonb_agg(d.used order by d.department_code),'[]')
      from (select b.department_code, round(100.0*sum(b.spent_satang)/sum(b.budget_satang))::integer as used
        from public.department_budgets b
        where b.org_id=p_org_id and private.in_viewed_branch(p_org_id,b.site_code)
          and b.fiscal_year=(select max(x.fiscal_year) from public.department_budgets x
            where x.org_id=b.org_id and x.department_code=b.department_code)
        group by b.department_code having sum(b.budget_satang)>0) d));
  end if;
  return counts;
end $$;
revoke all on function public.scene_counts(uuid) from public,anon,service_role;
grant execute on function public.scene_counts(uuid) to authenticated;
