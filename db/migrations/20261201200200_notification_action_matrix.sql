-- Integrate #637 notifications with the #340 action matrix (#735, #737).
-- The defaults table arrived after the action-policy sweep in 20261201140000.
create policy module_view on public.notification_defaults as restrictive for select to authenticated
  using(private.has_module_action(org_id,'notifications','access'));
create trigger guard_module_action before insert or update or delete on public.notification_defaults
  for each row execute function private.guard_module_action();

-- Link an inbox assignment to its conversation, like the SLA warnings do.
create or replace function private.notify_completion_source()
returns trigger language plpgsql security definer set search_path='' as $$
declare recipient uuid;
begin
 if tg_table_name='video_meeting_participants' then
  if new.invited and new.role<>'host' and (tg_op='INSERT' or not old.invited) then
   perform private.notify(new.org_id,new.user_id,auth.uid(),'meeting_invited','You have a meeting invitation. / คุณได้รับคำเชิญประชุม','/meetings/'||new.meeting_id);
  end if;
 elsif tg_table_name='inbox_threads' then
  if new.assigned_to is not null and (tg_op='INSERT' or new.assigned_to is distinct from old.assigned_to) then
   perform private.notify(new.org_id,new.assigned_to,auth.uid(),'inbox_assigned','An inbox conversation was assigned to you. / มีบทสนทนามอบหมายให้คุณ','/crm/inbox?thread='||new.id);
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
