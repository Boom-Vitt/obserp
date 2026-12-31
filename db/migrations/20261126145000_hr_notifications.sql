-- HR events stay in the private in-app feed. They are not mobile push events.
alter table public.notifications drop constraint notifications_event_check;
alter table public.notifications add constraint notifications_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached','telesale_callback','appointment_booked','appointment_rescheduled','appointment_cancelled','hr_approval_requested','hr_request_changed'));
alter table public.notification_preferences drop constraint notification_preferences_event_check;
alter table public.notification_preferences add constraint notification_preferences_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached','telesale_callback','appointment_booked','appointment_rescheduled','appointment_cancelled','hr_approval_requested','hr_request_changed'));

create function private.notify_hr_request() returns trigger language plpgsql security definer set search_path='' as $$
declare employee uuid; yr integer; manager uuid; submitted boolean; link text;
begin
  if tg_table_name='expense_claims' then
    employee:=new.employee;
    yr:=extract(year from coalesce(new.submitted_at,now()) at time zone 'Asia/Bangkok');
    submitted:=new.status::text='submitted';
    link:='/expenses/'||new.id;
  else
    employee:=new.employee_id; yr:=new.year; submitted:=new.status='pending';
    link:=case when tg_table_name='hr_leave_requests' then '/hr' else '/hr/requests' end||'?year='||yr;
  end if;
  if tg_op='UPDATE' and new.status is not distinct from old.status then return null; end if;
  if submitted then
    select manager_id into manager from public.hr_leave_allowances where org_id=new.org_id and employee_id=employee and year=yr;
    if manager is not null then
      perform private.notify(new.org_id,manager,auth.uid(),'hr_approval_requested','An HR request needs your review. / มีคำขอฝ่ายบุคคลรอคุณพิจารณา',link);
    end if;
  elsif tg_op='UPDATE' then
    perform private.notify(new.org_id,employee,auth.uid(),'hr_request_changed','Your HR request changed status. / คำขอฝ่ายบุคคลของคุณเปลี่ยนสถานะ',link);
  end if;
  return null;
end;
$$;
revoke all on function private.notify_hr_request() from public,anon,authenticated,service_role;
create trigger notify_hr_leave after insert or update of status on public.hr_leave_requests for each row execute function private.notify_hr_request();
create trigger notify_hr_overtime after insert or update of status on public.hr_overtime_requests for each row execute function private.notify_hr_request();
create trigger notify_hr_benefit after insert or update of status on public.hr_benefit_claims for each row execute function private.notify_hr_request();
create trigger notify_hr_expense after insert or update of status on public.expense_claims for each row execute function private.notify_hr_request();

create function private.notify_hr_manager_change() returns trigger language plpgsql security definer set search_path='' as $$
begin
  if new.manager_id is distinct from old.manager_id and (
    exists(select 1 from public.hr_leave_requests where org_id=new.org_id and employee_id=new.employee_id and year=new.year and status='pending') or
    exists(select 1 from public.hr_overtime_requests where org_id=new.org_id and employee_id=new.employee_id and year=new.year and status='pending') or
    exists(select 1 from public.hr_benefit_claims where org_id=new.org_id and employee_id=new.employee_id and year=new.year and status='pending') or
    exists(select 1 from public.expense_claims where org_id=new.org_id and employee=new.employee_id and extract(year from submitted_at at time zone 'Asia/Bangkok')=new.year and status='submitted')
  ) then
    perform private.notify(new.org_id,new.manager_id,auth.uid(),'hr_approval_requested','Your reporting line has pending HR requests. / มีคำขอฝ่ายบุคคลรอพิจารณาในทีมของคุณ','/hr');
  end if;
  return null;
end;
$$;
revoke all on function private.notify_hr_manager_change() from public,anon,authenticated,service_role;
create trigger notify_hr_manager_change after update of manager_id on public.hr_leave_allowances for each row execute function private.notify_hr_manager_change();
