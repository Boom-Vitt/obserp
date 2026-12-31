-- Hospital scene counts, rules after pr-ci's gate and the commander's rulings (#944, 2026-12-08). Starts from the latest
-- definition, 20261231080240_scene_counts.sql, and changes only these:
-- - owner or admin is private.is_org_staff, the workspace role in public.memberships, as the security_events,
--   department_budgets and video meeting policies read it;
-- - security events leave out break-glass rows unless the caller also has records access, as security_events_read does;
-- - people in live meetings count only the live meetings the caller hosts or is admitted to, by the helpers
--   video_meeting_participants_read uses (an owner or admin hosts every meeting there). In none: no number;
-- - budget use also goes to a finance desk bound to sites (a site executive, say), and counts only the rows the caller
--   reads through budget_read: private.is_org_staff, or private.erp_scope_allows with the row's site and department,
--   the helper that policy calls. So an owner or admin reads every row, a bound desk the departments its binding
--   lists at its sites, and an unbound desk that is not owner or admin (an accountant, a group executive) none;
-- - the workspace-wide count of AI conversations is gone: no rule lets a caller oversee other people's conversations.
--   The caller's own count stays.
create or replace function public.scene_counts(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare
  me uuid := (select auth.uid());
  today date := (now() at time zone 'Asia/Bangkok')::date;
  day_start timestamptz := today::timestamp at time zone 'Asia/Bangkok';
  hour_start timestamptz := date_trunc('hour', now());
  modules text[]; finance boolean; admin boolean; counts jsonb;
begin
  if not private.is_org_member(p_org_id) then
    raise exception 'Scene counts access denied' using errcode='42501';
  end if;
  select coalesce(array_agg(distinct split_part(v.permission_key,':',1)),'{}') into modules
  from public.user_roles u
  join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
  join public.role_permissions v on v.role_key=u.role_key and v.permission_key like '%:access'
  where u.org_id=p_org_id and u.user_id=me
    and not exists(select from public.staff_role_bindings b where (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key));
  -- A finance desk: a role other than base staff holding finance:edit or finance:approve, unbound or by an approved binding.
  finance := exists(select from public.user_roles u
    left join public.staff_role_bindings b using(org_id,user_id,role_key)
    join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
    where u.org_id=p_org_id and u.user_id=me and u.role_key<>'member' and (b.role_key is null or b.active)
      and exists(select from public.role_permissions v where v.role_key=u.role_key and v.permission_key in ('finance:edit','finance:approve')));
  admin := private.is_org_staff(p_org_id);

  counts := jsonb_build_object('holiday_today',
    exists(select from public.hr_leave_holidays h where h.org_id=p_org_id and h.day=today));
  if 'meetings'=any(modules) then
    -- Live is the meeting's own status; a person is in it by the meeting page's presence rule.
    counts := counts || (select jsonb_build_object(
        'meetings_today', count(*) filter (where m.scheduled_date=today and m.status<>'cancelled'),
        'meetings_live', count(*) filter (where m.status='live'))
      from public.video_meetings m where m.org_id=p_org_id and (m.scheduled_date=today or m.status='live'))
      || coalesce((select jsonb_build_object('meeting_people', count(p.user_id))
        from public.video_meetings m
        left join public.video_meeting_participants p on p.org_id=m.org_id and p.meeting_id=m.id and p.admission_status='admitted'
          and p.peer_session_id is not null and p.last_seen_at>now()-interval '30 seconds'
        where m.org_id=p_org_id and m.status='live'
          and (private.is_meeting_host(p_org_id,m.id) or private.is_meeting_admitted(p_org_id,m.id))
        having count(distinct m.id)>0),'{}');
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
        where e.org_id=p_org_id and e.created_at>=now()-interval '24 hours'
          and (e.source is distinct from 'break_glass' or private.records_module(p_org_id))));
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
  if admin or finance then
    counts := counts || jsonb_build_object('budget_use', (select coalesce(jsonb_agg(d.used order by d.department_code),'[]')
      from (select b.department_code, round(100.0*sum(b.spent_satang)/sum(b.budget_satang))::integer as used
        from public.department_budgets b
        where b.org_id=p_org_id and private.in_viewed_branch(p_org_id,b.site_code)
          -- budget_read's own rule (admin is its is_org_staff leg), so no row counts that the table would not show.
          and (admin or private.erp_scope_allows(b.org_id,'{finance,requisitions}','access',array[b.site_code],array[b.department_code]))
          and b.fiscal_year=(select max(x.fiscal_year) from public.department_budgets x
            where x.org_id=b.org_id and x.department_code=b.department_code)
        group by b.department_code having sum(b.budget_satang)>0) d));
  end if;
  return counts;
end $$;
revoke all on function public.scene_counts(uuid) from public,anon,service_role;
grant execute on function public.scene_counts(uuid) to authenticated;
