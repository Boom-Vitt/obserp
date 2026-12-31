-- Notification center (issue #370, first slice). One per-user feed for the whole workspace, plus a
-- per-event choice of channels. Rows are written only by triggers through private.notify; a member can
-- read their own rows and mark them read. The event list is repeated in lib/notifications/events.ts and
-- lib/notifications/events.test.ts fails when the two drift.
--
-- This slice delivers in-app. The email and push choices are stored for the delivery workers that follow.

create table public.notifications (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  recipient_id uuid not null,
  actor_id uuid references auth.users(id) on delete set null,
  event text not null check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted')),
  message text not null check (length(btrim(message)) between 1 and 500),
  -- In-app path only: a single leading slash, so a row can never point outside the app.
  link text check (link ~ '^/[A-Za-z0-9_-]' and length(link) <= 300),
  -- Set when the row mirrors a ticket notification; the two then share their read state.
  ticket_notification_id uuid,
  read_at timestamptz,
  created_at timestamptz not null default now(),
  unique (org_id, id),
  foreign key (org_id, recipient_id) references public.memberships(org_id, user_id) on delete cascade,
  foreign key (org_id, ticket_notification_id) references public.ticket_notifications(org_id, id) on delete cascade
);
create index notifications_recipient_idx
  on public.notifications(org_id, recipient_id, read_at nulls first, created_at desc, id);
create index notifications_actor_id_fk_idx on public.notifications(actor_id);
-- One mirror per ticket notification (nulls stay distinct, so other events are unaffected).
create unique index notifications_ticket_notification_key
  on public.notifications(org_id, ticket_notification_id);

-- A missing row means the defaults: in-app on, email off, push off.
create table public.notification_preferences (
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null,
  event text not null check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted')),
  in_app boolean not null default true,
  email boolean not null default false,
  push boolean not null default false,
  updated_at timestamptz not null default now(),
  primary key (org_id, user_id, event),
  foreign key (org_id, user_id) references public.memberships(org_id, user_id) on delete cascade
);
create trigger set_updated_at before update on public.notification_preferences
  for each row execute function public.set_updated_at();

do $$ declare t text; begin
  foreach t in array array['notifications','notification_preferences'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from anon,authenticated',t);
  end loop;
end $$;

-- Feed: the recipient reads their rows and may only set read_at.
grant select on public.notifications to authenticated;
grant update (read_at) on public.notifications to authenticated;
create policy notifications_read on public.notifications for select to authenticated
  using (private.is_org_member(org_id) and recipient_id = (select auth.uid()));
create policy notifications_update on public.notifications for update to authenticated
  using (private.is_org_member(org_id) and recipient_id = (select auth.uid()))
  with check (private.is_org_member(org_id) and recipient_id = (select auth.uid()));

-- Preferences: each member manages only their own rows.
grant select, insert, update on public.notification_preferences to authenticated;
create policy notification_preferences_read on public.notification_preferences for select to authenticated
  using (private.is_org_member(org_id) and user_id = (select auth.uid()));
create policy notification_preferences_insert on public.notification_preferences for insert to authenticated
  with check (private.is_org_member(org_id) and user_id = (select auth.uid()));
create policy notification_preferences_update on public.notification_preferences for update to authenticated
  using (private.is_org_member(org_id) and user_id = (select auth.uid()))
  with check (private.is_org_member(org_id) and user_id = (select auth.uid()));

-- The only writer of the feed. It drops the notification, instead of failing the source write, when the
-- recipient has left the workspace or switched the event off in-app.
create function private.notify(
  p_org uuid, p_recipient uuid, p_actor uuid, p_event text, p_message text, p_link text,
  p_ticket_notification uuid default null
) returns void language plpgsql security definer set search_path = '' as $$
begin
  if not exists (select 1 from public.memberships m where m.org_id = p_org and m.user_id = p_recipient) then return; end if;
  if exists (
    select 1 from public.notification_preferences p
    where p.org_id = p_org and p.user_id = p_recipient and p.event = p_event and not p.in_app
  ) then return; end if;
  insert into public.notifications(org_id, recipient_id, actor_id, event, message, link, ticket_notification_id)
  values (p_org, p_recipient, p_actor, p_event, left(btrim(p_message), 500), p_link, p_ticket_notification);
end;
$$;
revoke all on function private.notify(uuid,uuid,uuid,text,text,text,uuid) from public, anon, authenticated, service_role;

-- Ticket notifications (assigned, mentioned, status changed) also land in the center.
create function private.mirror_ticket_notification()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  perform private.notify(new.org_id, new.recipient_id, new.actor_id, 'ticket_' || new.kind, new.message,
    '/tickets/' || new.ticket_id, new.id);
  return null;
end;
$$;
revoke all on function private.mirror_ticket_notification() from public, anon, authenticated, service_role;
-- The kind filter keeps a future ticket kind from failing ticket writes before it is added to the events above.
create trigger mirror_ticket_notification after insert on public.ticket_notifications
  for each row when (new.kind in ('assigned','mentioned','status_changed'))
  execute function private.mirror_ticket_notification();

-- Reading a notification in the center or on the ticket board marks the other copy read too. Each
-- trigger fires only on an unread-to-read change and updates only unread rows, so the pair cannot loop.
create function private.sync_notification_read()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  if tg_table_name = 'notifications' then
    update public.ticket_notifications t set read_at = new.read_at
    where t.org_id = new.org_id and t.id = new.ticket_notification_id and t.read_at is null;
  else
    update public.notifications n set read_at = new.read_at
    where n.org_id = new.org_id and n.ticket_notification_id = new.id and n.read_at is null;
  end if;
  return null;
end;
$$;
revoke all on function private.sync_notification_read() from public, anon, authenticated, service_role;
create trigger sync_notification_read after update of read_at on public.notifications
  for each row when (old.read_at is null and new.read_at is not null and new.ticket_notification_id is not null)
  execute function private.sync_notification_read();
create trigger sync_notification_read after update of read_at on public.ticket_notifications
  for each row when (old.read_at is null and new.read_at is not null)
  execute function private.sync_notification_read();

-- The member who sent an invitation hears when it is accepted. The message is the invited address,
-- which the inviter typed; the page adds the Thai or English wording.
create function private.notify_invitation_accepted()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  if new.invited_by is not null and new.invited_by is distinct from new.accepted_by then
    perform private.notify(new.org_id, new.invited_by, new.accepted_by, 'invitation_accepted', new.email, '/settings');
  end if;
  return null;
end;
$$;
revoke all on function private.notify_invitation_accepted() from public, anon, authenticated, service_role;
create trigger notify_invitation_accepted after update of status on public.invitations
  for each row when (old.status is distinct from new.status and new.status = 'accepted')
  execute function private.notify_invitation_accepted();

-- Unread ticket notifications that already exist appear in the center after the upgrade.
insert into public.notifications(org_id, recipient_id, actor_id, event, message, link, ticket_notification_id, created_at)
select org_id, recipient_id, actor_id, 'ticket_' || kind, message, '/tickets/' || ticket_id, id, created_at
from public.ticket_notifications where read_at is null;

-- Every new public column is registered in the privacy classification register. Both tables link to a
-- workspace member and the feed holds free text, so they start as personal and unreviewed.
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r'
  and c.relname in ('notifications','notification_preferences')
on conflict do nothing;

-- Module access. Every built-in role holds it, as lib/rbac/modules.ts declares: the center shows only the
-- caller's own rows.
insert into public.permissions(key,name_en,name_th) values ('notifications:access','Notifications','การแจ้งเตือน')
on conflict do nothing;
insert into public.role_permissions(role_key,permission_key) values
  ('owner','notifications:access'),('admin','notifications:access'),('accountant','notifications:access'),('sales','notifications:access'),
  ('telesale','notifications:access'),('warehouse','notifications:access'),('hr','notifications:access'),('clinic_staff','notifications:access'),
  ('practitioner','notifications:access'),('member','notifications:access')
on conflict do nothing;
