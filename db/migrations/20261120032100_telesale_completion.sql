-- Effective-day targets preserve the values used by historical daily reports.
create table public.telesale_target_history (
  org_id uuid not null,
  agent_id uuid not null,
  effective_date date not null,
  daily_calls integer not null check(daily_calls between 0 and 10000),
  daily_connects integer not null check(daily_connects between 0 and 10000),
  daily_conversions integer not null check(daily_conversions between 0 and 10000),
  primary key(org_id,agent_id,effective_date),
  foreign key(org_id,agent_id) references public.memberships(org_id,user_id) on delete cascade
);
alter table public.telesale_target_history enable row level security;
alter table public.telesale_target_history force row level security;
revoke all on public.telesale_target_history from public,anon,authenticated,service_role;
grant select on public.telesale_target_history to authenticated;
create policy telesale_history_read on public.telesale_target_history for select to authenticated
  using(private.telesale_actor(org_id,agent_id));
insert into private.guardrail_table_rules values
  ('public','telesale_target_history','module','{telesale}','{telesale}','Telesale module plus existing own-agent and administrator history visibility');
create policy guardrail_session on public.telesale_target_history as restrictive for all to authenticated
  using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
create policy guardrail_module_read on public.telesale_target_history as restrictive for select to authenticated
  using (private.has_any_module(org_id,'{telesale}'::text[]));
create policy guardrail_module_insert on public.telesale_target_history as restrictive for insert to authenticated
  with check (private.has_any_module(org_id,'{telesale}'::text[]));
create policy guardrail_module_update on public.telesale_target_history as restrictive for update to authenticated
  using (private.has_any_module(org_id,'{telesale}'::text[])) with check (private.has_any_module(org_id,'{telesale}'::text[]));
create policy guardrail_module_delete on public.telesale_target_history as restrictive for delete to authenticated
  using (private.has_any_module(org_id,'{telesale}'::text[]));

create function private.snapshot_telesale_target()
returns trigger language plpgsql security definer set search_path='' as $$
begin
  insert into public.telesale_target_history(org_id,agent_id,effective_date,daily_calls,daily_connects,daily_conversions)
  values(new.org_id,new.agent_id,(now() at time zone 'Asia/Bangkok')::date,new.daily_calls,new.daily_connects,new.daily_conversions)
  on conflict(org_id,agent_id,effective_date) do update set
    daily_calls=excluded.daily_calls,daily_connects=excluded.daily_connects,daily_conversions=excluded.daily_conversions;
  return null;
end;
$$;
revoke all on function private.snapshot_telesale_target() from public,anon,authenticated,service_role;
create trigger snapshot_telesale_target after insert or update on public.telesale_targets
  for each row execute function private.snapshot_telesale_target();
insert into public.telesale_target_history(org_id,agent_id,effective_date,daily_calls,daily_connects,daily_conversions)
  select org_id,agent_id,(now() at time zone 'Asia/Bangkok')::date,daily_calls,daily_connects,daily_conversions from public.telesale_targets;

alter table public.notifications drop constraint notifications_event_check;
alter table public.notifications add constraint notifications_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached','telesale_callback'));
alter table public.notification_preferences drop constraint notification_preferences_event_check;
alter table public.notification_preferences add constraint notification_preferences_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached','telesale_callback'));

create table private.telesale_callback_reminders (
  org_id uuid not null,
  call_id uuid not null,
  scheduled_at timestamptz not null,
  primary key(org_id,call_id,scheduled_at),
  foreign key(org_id,call_id) references public.telesale_calls(org_id,id) on delete cascade
);
revoke all on private.telesale_callback_reminders from public,anon,authenticated,service_role;
create index telesale_calls_callback_due_idx on public.telesale_calls(follow_up_at,org_id,id) where outcome='callback';

create function public.queue_telesale_callback_reminders()
returns jsonb language plpgsql security definer set search_path='' as $$
declare item record; inserted integer; queued integer:=0;
begin
  if coalesce(auth.role(),'')<>'service_role' then raise exception 'Callback worker access denied' using errcode='42501'; end if;
  for item in
    select c.org_id,c.id,c.agent_id,c.follow_up_at
    from public.telesale_calls c
    join public.activities a on a.org_id=c.org_id and a.id=c.follow_up_activity_id
    join public.memberships m on m.org_id=c.org_id and m.user_id=c.agent_id
    where c.outcome='callback' and c.follow_up_at<=now() and not a.done and a.type='follow_up'
      and a.owner=c.agent_id and m.role in ('owner','admin','member') and m.deactivated_at is null
      and not exists(select 1 from private.telesale_callback_reminders r where r.org_id=c.org_id and r.call_id=c.id and r.scheduled_at=c.follow_up_at)
    order by c.follow_up_at,c.id limit 500 for update of c,a skip locked
  loop
    insert into private.telesale_callback_reminders(org_id,call_id,scheduled_at) values(item.org_id,item.id,item.follow_up_at) on conflict do nothing;
    get diagnostics inserted=row_count;
    if inserted=1 then
      perform private.notify(item.org_id,item.agent_id,null,'telesale_callback','ถึงกำหนดโทรกลับแล้ว / Telesale callback due','/telesale');
      queued:=queued+1;
    end if;
  end loop;
  return jsonb_build_object('queued',queued);
end;
$$;
revoke all on function public.queue_telesale_callback_reminders() from public,anon,authenticated,service_role;
grant execute on function public.queue_telesale_callback_reminders() to service_role;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'telesale_target_history',c.column_name,case when c.column_name='agent_id' then 'personal' else 'internal' end,'unverified',true
from information_schema.columns c where c.table_schema='public' and c.table_name='telesale_target_history';
