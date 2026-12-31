-- Complete delivery channels and sources while preserving per-member choices (#370, from PR #637).
-- Every event reaches a member through private.notification_emit only, so each channel gets at most one
-- delivery per event. HR events stay in the in-app feed (20261126145000_hr_notifications.sql), and the
-- new-sign-in email keeps its own account-level queue (20261201130000_account_device_alerts.sql).
alter table public.notifications drop constraint notifications_event_check;
alter table public.notifications add constraint notifications_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached','telesale_callback','appointment_booked','appointment_rescheduled','appointment_cancelled','hr_approval_requested','hr_request_changed','hr_employee_due','invitation_expiring','meeting_invited','ticket_due','inbox_assigned','work_approval_requested','chat_mentioned','work_assigned'));
alter table public.notification_preferences drop constraint notification_preferences_event_check;
alter table public.notification_preferences add constraint notification_preferences_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached','telesale_callback','appointment_booked','appointment_rescheduled','appointment_cancelled','hr_approval_requested','hr_request_changed','hr_employee_due','invitation_expiring','meeting_invited','ticket_due','inbox_assigned','work_approval_requested','chat_mentioned','work_assigned'));
alter table private.mobile_push_deliveries drop constraint mobile_push_deliveries_event_check;
alter table private.mobile_push_deliveries add constraint mobile_push_deliveries_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached','telesale_callback','appointment_booked','appointment_rescheduled','appointment_cancelled','invitation_expiring','meeting_invited','ticket_due','inbox_assigned','work_approval_requested','chat_mentioned','work_assigned'));

alter table public.notifications add column invitation_id uuid references public.invitations(id) on delete set null;
create index notifications_invitation_fk on public.notifications(invitation_id);
create index notifications_read_retention on public.notifications(read_at) where read_at is not null;

create table public.notification_defaults (
 org_id uuid not null references public.organizations(id) on delete cascade,
 event text not null,
 in_app boolean not null default true,
 email boolean not null default false,
 push boolean not null default false,
 updated_at timestamptz not null default now(),
 primary key(org_id,event),
 constraint notification_defaults_event_check check(event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached','telesale_callback','appointment_booked','appointment_rescheduled','appointment_cancelled','hr_approval_requested','hr_request_changed','hr_employee_due','invitation_expiring','meeting_invited','ticket_due','inbox_assigned','work_approval_requested','chat_mentioned','work_assigned'))
);
alter table public.notification_defaults enable row level security;
alter table public.notification_defaults force row level security;
revoke all on public.notification_defaults from public,anon,authenticated,service_role;
grant select on public.notification_defaults to authenticated;
create policy notification_defaults_read on public.notification_defaults for select to authenticated using(private.is_org_member(org_id));
create policy guardrail_session on public.notification_defaults as restrictive for all to authenticated
 using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));
create policy guardrail_module_read on public.notification_defaults as restrictive for select to authenticated using(private.has_any_module(org_id,'{notifications}'::text[]));
create policy guardrail_module_insert on public.notification_defaults as restrictive for insert to authenticated with check(private.has_any_module(org_id,'{notifications}'::text[]));
create policy guardrail_module_update on public.notification_defaults as restrictive for update to authenticated using(private.has_any_module(org_id,'{notifications}'::text[])) with check(private.has_any_module(org_id,'{notifications}'::text[]));
create policy guardrail_module_delete on public.notification_defaults as restrictive for delete to authenticated using(private.has_any_module(org_id,'{notifications}'::text[]));
insert into private.guardrail_table_rules values('public','notification_defaults','module','{notifications}','{notifications}','Staff-managed channel defaults; members read their active workspace defaults');

create function private.notification_choice(p_org uuid,p_user uuid,p_event text,p_channel text)
returns boolean language sql stable security definer set search_path='' as $$
 select coalesce((select case p_channel when 'in_app' then p.in_app when 'email' then p.email when 'push' then p.push end
   from public.notification_preferences p where p.org_id=p_org and p.user_id=p_user and p.event=p_event),
  (select case p_channel when 'in_app' then d.in_app when 'email' then d.email when 'push' then d.push end
   from public.notification_defaults d where d.org_id=p_org and d.event=p_event),p_channel='in_app');
$$;
revoke all on function private.notification_choice(uuid,uuid,text,text) from public,anon,authenticated,service_role;

create function public.set_notification_default(p_org_id uuid,p_event text,p_channel text,p_enabled boolean)
returns void language plpgsql security definer set search_path='' as $$
begin
 perform private.require_module_action(p_org_id,'notifications','edit');
 if not private.session_assurance_allowed() or not private.is_org_staff(p_org_id) or not ('notifications:access'=any(public.my_permissions(p_org_id))) then
  raise exception 'Notification administration access denied' using errcode='42501';
 end if;
 if p_channel is null or p_channel not in ('in_app','email','push') or p_enabled is null then raise exception 'Invalid channel' using errcode='22023'; end if;
 insert into public.notification_defaults(org_id,event) values(p_org_id,p_event) on conflict do nothing;
 update public.notification_defaults set
  in_app=case when p_channel='in_app' then p_enabled else in_app end,
  email=case when p_channel='email' then p_enabled else email end,
  push=case when p_channel='push' then p_enabled else push end,updated_at=now()
 where org_id=p_org_id and event=p_event;
 insert into public.audit_log(org_id,actor_id,entity,action,summary)
 values(p_org_id,auth.uid(),'notification_defaults','updated','Updated workspace notification channel defaults');
end $$;
create function public.set_notification_preference(p_org_id uuid,p_event text,p_channel text,p_enabled boolean)
returns void language plpgsql security definer set search_path='' as $$
begin
 perform private.require_module_action(p_org_id,'notifications','edit');
 if not private.session_assurance_allowed() or not private.is_org_member(p_org_id) or not ('notifications:access'=any(public.my_permissions(p_org_id))) then
  raise exception 'Notification access denied' using errcode='42501';
 end if;
 if p_channel is null or p_channel not in ('in_app','email','push') or p_enabled is null then raise exception 'Invalid channel' using errcode='22023'; end if;
 insert into public.notification_preferences(org_id,user_id,event,in_app,email,push)
 values(p_org_id,auth.uid(),p_event,private.notification_choice(p_org_id,auth.uid(),p_event,'in_app'),
  private.notification_choice(p_org_id,auth.uid(),p_event,'email'),private.notification_choice(p_org_id,auth.uid(),p_event,'push'))
 on conflict do nothing;
 update public.notification_preferences set
  in_app=case when p_channel='in_app' then p_enabled else in_app end,
  email=case when p_channel='email' then p_enabled else email end,
  push=case when p_channel='push' then p_enabled else push end
 where org_id=p_org_id and user_id=auth.uid() and event=p_event;
end $$;
revoke all on function public.set_notification_default(uuid,text,text,boolean),public.set_notification_preference(uuid,text,text,boolean) from public,anon,service_role;
grant execute on function public.set_notification_default(uuid,text,text,boolean),public.set_notification_preference(uuid,text,text,boolean) to authenticated;

-- The module each event comes from. Events without one (account and invitation notices) need only
-- the notifications module. A missing entry returns null, which the recipient check below refuses;
-- supabase/tests/notification_completion.sql fails when an allowed event has no entry.
create function private.notification_event_permission(p_event text)
returns text language sql immutable set search_path='' as $$
 select case
  when p_event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','ticket_due') then 'tickets:access'
  when p_event in ('new_sign_in','invitation_accepted','invitation_expiring') then 'notifications:access'
  when p_event in ('approval_requested','agent_completed') then 'assistant:access'
  when p_event='ocr_completed' then 'documents:access'
  when p_event in ('chat_message','chat_mentioned') then 'chat:access'
  when p_event in ('inbox_sla_warning','inbox_sla_breached','inbox_assigned') then 'crm_inbox:access'
  when p_event='telesale_callback' then 'telesale:access'
  when p_event in ('appointment_booked','appointment_rescheduled','appointment_cancelled') then 'appointments:access'
  when p_event in ('hr_approval_requested','hr_request_changed','hr_employee_due') then 'hr:access'
  when p_event='meeting_invited' then 'meetings:access'
  when p_event in ('work_approval_requested','work_assigned') then 'work:access'
 end;
$$;
revoke all on function private.notification_event_permission(text) from public,anon,authenticated,service_role;

-- Who may receive an event on any channel: an active (not deactivated) member holding the notifications
-- module and the event's source module. Both delivery workers recheck it before sending.
create or replace function private.mobile_push_allowed(p_org uuid,p_user uuid,p_event text)
returns boolean language sql stable security definer set search_path='' as $$
 select exists(select 1 from public.memberships m where m.org_id=p_org and m.user_id=p_user and m.deactivated_at is null
   and (p_event not in ('approval_requested','work_approval_requested','invitation_accepted','invitation_expiring','hr_employee_due') or m.role in ('owner','admin')))
 and exists(select 1 from public.user_roles u join public.role_permissions r on r.role_key=u.role_key
   where u.org_id=p_org and u.user_id=p_user and r.permission_key='notifications:access')
 and exists(select 1 from public.user_roles u join public.role_permissions r on r.role_key=u.role_key
   where u.org_id=p_org and u.user_id=p_user and r.permission_key=private.notification_event_permission(p_event));
$$;

-- Historical source text must disappear when its source module is revoked.
create function private.notification_source_allowed(p_org uuid,p_event text)
returns boolean language sql stable security definer set search_path='' as $$
 select private.mobile_push_allowed(p_org,auth.uid(),p_event);
$$;
revoke all on function private.notification_source_allowed(uuid,text) from public,anon,authenticated,service_role;
grant execute on function private.notification_source_allowed(uuid,text) to authenticated;
create policy notification_source_access on public.notifications as restrictive for all to authenticated
 using(private.notification_source_allowed(org_id,event)) with check(private.notification_source_allowed(org_id,event));

create table private.notification_email_deliveries (
 id uuid primary key default gen_random_uuid(),
 org_id uuid not null,
 recipient_id uuid not null,
 event text not null,
 source_key text not null,
 available_at timestamptz not null default now(),
 expires_at timestamptz not null default now()+interval '1 day',
 attempts integer not null default 0,
 lease_token uuid,
 foreign key(org_id,recipient_id) references public.memberships(org_id,user_id) on delete cascade,
 unique(org_id,recipient_id,event,source_key)
);
create index notification_email_recipient_fk on private.notification_email_deliveries(org_id,recipient_id);
create index notification_email_due on private.notification_email_deliveries(available_at);
alter table private.notification_email_deliveries enable row level security;
alter table private.notification_email_deliveries force row level security;
revoke all on private.notification_email_deliveries from public,anon,authenticated,service_role;

create function private.notification_emit(p_org uuid,p_recipient uuid,p_actor uuid,p_event text,p_message text,p_link text,
 p_ticket uuid default null,p_invitation uuid default null,p_source text default null)
returns void language plpgsql security definer set search_path='' as $$
declare source uuid:=gen_random_uuid();
begin
 if not private.mobile_push_allowed(p_org,p_recipient,p_event) then return; end if;
 if private.notification_choice(p_org,p_recipient,p_event,'in_app') then
  insert into public.notifications(id,org_id,recipient_id,actor_id,event,message,link,ticket_notification_id,invitation_id)
  values(source,p_org,p_recipient,p_actor,p_event,left(btrim(p_message),500),p_link,p_ticket,p_invitation);
 end if;
 if p_event not like 'hr\_%' and p_event<>'new_sign_in' and private.notification_choice(p_org,p_recipient,p_event,'email') then
  insert into private.notification_email_deliveries(id,org_id,recipient_id,event,source_key)
  values(source,p_org,p_recipient,p_event,coalesce(p_source,source::text)) on conflict do nothing;
 end if;
 if p_event not like 'hr\_%' and private.notification_choice(p_org,p_recipient,p_event,'push') then
  insert into private.mobile_push_deliveries(device_id,event,source_key)
  select d.id,p_event,coalesce(p_source,source::text) from private.mobile_push_devices d where d.org_id=p_org and d.user_id=p_recipient on conflict do nothing;
 end if;
end $$;
revoke all on function private.notification_emit(uuid,uuid,uuid,text,text,text,uuid,uuid,text) from public,anon,authenticated,service_role;
create or replace function private.notify(p_org uuid,p_recipient uuid,p_actor uuid,p_event text,p_message text,p_link text,p_ticket_notification uuid default null)
returns void language sql security definer set search_path='' as $$
 select private.notification_emit(p_org,p_recipient,p_actor,p_event,p_message,p_link,p_ticket_notification);
$$;
create or replace function private.notify_mobile_result(p_org uuid,p_user uuid,p_event text,p_source text,p_link text)
returns void language sql security definer set search_path='' as $$
 select private.notification_emit(p_org,p_user,null,p_event,'Open obserp to review the update.',p_link,null,null,p_source);
$$;
create table private.notification_reminders (
 kind text not null,
 source_id uuid not null,
 recipient_id uuid not null,
 source_version text not null,
 created_at timestamptz not null default now(),
 primary key(kind,source_id,recipient_id,source_version)
);
alter table private.notification_reminders enable row level security;
alter table private.notification_reminders force row level security;
revoke all on private.notification_reminders from public,anon,authenticated,service_role;
create index notification_reminders_retention on private.notification_reminders(created_at);

-- Main's chat rules decide who hears about a message (20261124100000_team_chat_slack_delivery.sql):
-- 'none' (muted) hears nothing, 'mentions' hears direct mentions and @channel/@here, 'all' hears every
-- message. A direct mention arrives as chat_mentioned instead of chat_message, once per message even
-- when an edit removes and restores it.
create or replace function private.notify_chat_message()
returns trigger language plpgsql security definer set search_path='' as $$
declare recipient uuid;
begin
 if new.deleted_at is not null then return null; end if;
 if tg_op='INSERT' then
  for recipient in select user_id from public.chat_channel_members where channel_id=new.channel_id and not muted
    and user_id<>new.author_id and not (new.mentions @> array[user_id])
    and (notify='all' or (notify='mentions' and new.broadcast_ids @> array[user_id])) loop
   perform private.notification_emit(new.org_id,recipient,new.author_id,'chat_message','New team message. Open chat to read it.','/chat?c='||new.channel_id,null,null,new.id::text);
  end loop;
 end if;
 for recipient in select user_id from public.chat_channel_members where channel_id=new.channel_id and not muted and notify<>'none'
   and user_id<>new.author_id and new.mentions @> array[user_id] loop
  insert into private.notification_reminders(kind,source_id,recipient_id,source_version)
   values('chat_mention',new.id,recipient,'1') on conflict do nothing;
  if found then
   perform private.notification_emit(new.org_id,recipient,new.author_id,'chat_mentioned','You were mentioned in team chat. / มีคนกล่าวถึงคุณในแชตทีม','/chat?c='||new.channel_id,null,null,new.id::text);
  end if;
 end loop;
 return null;
end $$;
create trigger notify_chat_mention_edit after update of mentions on public.chat_messages
 for each row when(old.mentions is distinct from new.mentions) execute function private.notify_chat_message();

create function public.claim_notification_email()
returns table(id uuid,lease_token uuid,to_address text,event text)
language plpgsql security definer set search_path='' as $$
begin
 delete from private.notification_email_deliveries q where (q.available_at<=now() and (q.expires_at<=now() or q.attempts>=5))
  or not private.mobile_push_allowed(q.org_id,q.recipient_id,q.event)
  or not private.notification_choice(q.org_id,q.recipient_id,q.event,'email')
  or (q.event in ('chat_message','chat_mentioned') and not exists(select 1 from public.chat_messages m join public.chat_channel_members cm on cm.channel_id=m.channel_id
   where m.id::text=q.source_key and m.org_id=q.org_id and m.deleted_at is null and cm.user_id=q.recipient_id
    and not cm.muted and cm.notify<>'none' and case when q.event='chat_mentioned' then m.mentions @> array[q.recipient_id]
     else cm.notify='all' or m.broadcast_ids @> array[q.recipient_id] end))
  or not exists(select 1 from auth.users u where u.id=q.recipient_id and u.email_confirmed_at is not null and u.email is not null);
 return query with due as(select q.id from private.notification_email_deliveries q where q.available_at<=now()
   order by q.available_at,q.id for update skip locked limit 10),
 leased as(update private.notification_email_deliveries q set attempts=q.attempts+1,available_at=now()+interval '10 minutes',lease_token=gen_random_uuid()
   from due where q.id=due.id returning q.*)
 select q.id,q.lease_token,u.email::text,q.event from leased q join auth.users u on u.id=q.recipient_id;
end $$;
create function public.finish_notification_email(p_id uuid,p_lease_token uuid,p_outcome text)
returns boolean language plpgsql security definer set search_path='' as $$
begin
 if p_outcome is null or p_outcome not in ('delivered','retry') then raise exception 'Invalid delivery outcome' using errcode='22023'; end if;
 perform 1 from private.notification_email_deliveries where id=p_id and lease_token=p_lease_token and available_at>now() for update;
 if not found then return false; end if;
 if p_outcome='delivered' then delete from private.notification_email_deliveries where id=p_id;
 else update private.notification_email_deliveries set lease_token=null where id=p_id; end if;
 return true;
end $$;
revoke all on function public.claim_notification_email(),public.finish_notification_email(uuid,uuid,text) from public,anon,authenticated;
grant execute on function public.claim_notification_email(),public.finish_notification_email(uuid,uuid,text) to service_role;

create or replace function public.claim_mobile_push()
returns table(id uuid,lease_token uuid,device_token text,language text,event text)
language plpgsql security definer set search_path='' as $$
begin
 delete from private.mobile_push_devices d where d.session_id is null or not exists(
  select 1 from auth.sessions s where s.id=d.session_id and s.user_id=d.user_id and (s.not_after is null or s.not_after>now()));
 delete from private.mobile_push_deliveries q using private.mobile_push_devices d where q.device_id=d.id
  and ((q.available_at<=now() and (q.expires_at<=now() or q.attempts>=5)) or not private.mobile_push_allowed(d.org_id,d.user_id,q.event)
   or not private.notification_choice(d.org_id,d.user_id,q.event,'push')
   or (q.event in ('chat_message','chat_mentioned') and not exists(select 1 from public.chat_messages m join public.chat_channel_members cm on cm.channel_id=m.channel_id
    where m.id::text=q.source_key and m.org_id=d.org_id and m.deleted_at is null and cm.user_id=d.user_id
     and not cm.muted and cm.notify<>'none' and case when q.event='chat_mentioned' then m.mentions @> array[d.user_id]
      else cm.notify='all' or m.broadcast_ids @> array[d.user_id] end)));
 return query with due as(select q.id from private.mobile_push_deliveries q where q.available_at<=now()
   order by q.available_at,q.id for update skip locked limit 10),
 leased as(update private.mobile_push_deliveries q set attempts=q.attempts+1,available_at=now()+interval '2 minutes',lease_token=gen_random_uuid()
   from due where q.id=due.id returning q.*)
 select q.id,q.lease_token,d.device_token,d.language,q.event from leased q join private.mobile_push_devices d on d.id=q.device_id;
end $$;

-- One push per device per sign-in (keyed by the session), and no second email: the sign-in email stays
-- in private.sign_in_email_deliveries, once per account.
create or replace function private.notify_account_sign_in()
returns trigger language plpgsql security definer set search_path='' as $$
declare workspace uuid;
begin
 insert into private.native_session_accounts(user_id) values(new.user_id) on conflict do nothing;
 for workspace in select m.org_id from public.memberships m where m.user_id=new.user_id loop
  perform private.notification_emit(workspace,new.user_id,null,'new_sign_in',
   'ตรวจสอบเซสชัน หากคุณไม่ได้เข้าสู่ระบบ / Review your sessions if you did not sign in.','/settings/security',null,null,new.id::text);
 end loop;
 if private.sign_in_email_allowed(new.user_id) then
  insert into private.sign_in_email_deliveries(user_id,source_session) values(new.user_id,new.id) on conflict do nothing;
 end if;
 return null;
end $$;

create function private.notify_completion_source()
returns trigger language plpgsql security definer set search_path='' as $$
declare recipient uuid;
begin
 if tg_table_name='video_meeting_participants' then
  if new.invited and new.role<>'host' and (tg_op='INSERT' or not old.invited) then
   perform private.notify(new.org_id,new.user_id,auth.uid(),'meeting_invited','You have a meeting invitation. / คุณได้รับคำเชิญประชุม','/meetings/'||new.meeting_id);
  end if;
 elsif tg_table_name='inbox_threads' then
  if new.assigned_to is not null and (tg_op='INSERT' or new.assigned_to is distinct from old.assigned_to) then
   perform private.notify(new.org_id,new.assigned_to,auth.uid(),'inbox_assigned','An inbox conversation was assigned to you. / มีบทสนทนามอบหมายให้คุณ','/crm/inbox');
  end if;
 elsif tg_table_name='activities' then
  if new.owner is not null and not new.done and (tg_op='INSERT' or new.owner is distinct from old.owner) then
   perform private.notify(new.org_id,new.owner,auth.uid(),'work_assigned','An activity was assigned to you. / มีกิจกรรมมอบหมายให้คุณ','/work');
  end if;
 elsif tg_table_name='work_proposals' then
  if new.status='pending' then
   for recipient in select user_id from public.memberships where org_id=new.org_id and role in ('owner','admin') and user_id<>new.proposed_by loop
    perform private.notify(new.org_id,recipient,new.proposed_by,'work_approval_requested','A work proposal needs review. / มีข้อเสนองานรอพิจารณา','/work');
   end loop;
  end if;
 end if;
 return null;
end $$;
revoke all on function private.notify_completion_source() from public,anon,authenticated,service_role;
create trigger notify_meeting_invitation after insert or update of invited on public.video_meeting_participants for each row execute function private.notify_completion_source();
create trigger notify_inbox_assignment after insert or update of assigned_to on public.inbox_threads for each row execute function private.notify_completion_source();
create trigger notify_work_approval after insert on public.work_proposals for each row execute function private.notify_completion_source();
create trigger notify_work_assignment after insert or update of owner on public.activities for each row execute function private.notify_completion_source();

create function public.maintain_notifications()
returns jsonb language plpgsql security definer set search_path='' as $$
declare item record; reminded integer:=0; due integer:=0; deleted integer:=0;
begin
 for item in select i.* from public.invitations i where i.status='pending' and i.invited_by is not null
   and not exists(select 1 from private.notification_reminders r where r.kind='invitation' and r.source_id=i.id and r.recipient_id=i.invited_by and r.source_version=extract(epoch from i.expires_at)::text)
   and i.expires_at<=now()+interval '1 day' and i.expires_at>now()-interval '7 days' order by i.expires_at,i.id limit 500 loop
  insert into private.notification_reminders(kind,source_id,recipient_id,source_version)
   values('invitation',item.id,item.invited_by,extract(epoch from item.expires_at)::text) on conflict do nothing;
  if found then
   perform private.notification_emit(item.org_id,item.invited_by,null,'invitation_expiring',
    'Your invitation is expiring. Renew its link in the notification center. / คำเชิญใกล้หมดอายุ กรุณาออกลิงก์ใหม่','/settings',null,item.id);
   reminded:=reminded+1;
  end if;
 end loop;
 for item in select t.* from public.tickets t where not t.done and t.assignee is not null
   and not exists(select 1 from private.notification_reminders r where r.kind='ticket' and r.source_id=t.id and r.recipient_id=t.assignee and r.source_version=t.due_date::text)
   and t.due_date<=(now() at time zone 'Asia/Bangkok')::date and t.due_date>=(now() at time zone 'Asia/Bangkok')::date-7
   order by t.due_date,t.id limit 500 loop
  insert into private.notification_reminders(kind,source_id,recipient_id,source_version)
   values('ticket',item.id,item.assignee,item.due_date::text) on conflict do nothing;
  if found then
   perform private.notify(item.org_id,item.assignee,null,'ticket_due','A ticket is due. / งานถึงกำหนดแล้ว','/tickets/'||item.id);
   due:=due+1;
  end if;
 end loop;
 delete from public.notifications where read_at<now()-interval '90 days';
 get diagnostics deleted=row_count;
 delete from private.notification_reminders where kind<>'chat_mention' and created_at<now()-interval '90 days';
 delete from private.notification_reminders r where kind='chat_mention' and not exists(select 1 from public.chat_messages m where m.id=r.source_id);
 delete from private.notification_email_deliveries where expires_at<=now() and available_at<=now();
 return jsonb_build_object('reminded',reminded,'due',due,'deleted',deleted);
end $$;
revoke all on function public.maintain_notifications() from public,anon,authenticated;
grant execute on function public.maintain_notifications() to service_role;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
 join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r' and c.relname in ('notifications','notification_defaults') on conflict do nothing;
