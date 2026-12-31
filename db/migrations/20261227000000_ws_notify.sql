-- Metadata-only PostgreSQL LISTEN/NOTIFY triggers for obserpd's WebSocket push bus.
-- Carries only routing identifiers (org_id, optional user_id, table, op, record id)
-- so zero PII, message bodies, or secrets ever transit pg_notify or WS fanout.

create or replace function public.obserp_notify_ws_event()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_row jsonb;
  v_org_id text;
  v_user_id text;
  v_record_id text;
  v_payload jsonb;
begin
  if tg_op = 'DELETE' then
    v_row := pg_catalog.to_jsonb(old);
  else
    v_row := pg_catalog.to_jsonb(new);
  end if;

  v_org_id := v_row->>'org_id';
  if v_org_id is null or v_org_id = '' then
    return null;
  end if;

  v_user_id := coalesce(v_row->>'recipient_id', v_row->>'user_id');
  v_record_id := v_row->>'id';

  v_payload := pg_catalog.jsonb_strip_nulls(
    pg_catalog.jsonb_build_object(
      'org_id', v_org_id,
      'user_id', v_user_id,
      'table', tg_table_name,
      'op', tg_op,
      'id', v_record_id
    )
  );

  perform pg_catalog.pg_notify('obserp_ws_events', v_payload::text);
  return null;
end;
$$;

revoke all on function public.obserp_notify_ws_event() from public, anon;

drop trigger if exists obserp_ws_notify_notifications on public.notifications;
create trigger obserp_ws_notify_notifications
  after insert or update or delete on public.notifications
  for each row execute function public.obserp_notify_ws_event();

drop trigger if exists obserp_ws_notify_chat_messages on public.chat_messages;
create trigger obserp_ws_notify_chat_messages
  after insert or update or delete on public.chat_messages
  for each row execute function public.obserp_notify_ws_event();

drop trigger if exists obserp_ws_notify_inbox_messages on public.inbox_messages;
create trigger obserp_ws_notify_inbox_messages
  after insert or update or delete on public.inbox_messages
  for each row execute function public.obserp_notify_ws_event();

drop trigger if exists obserp_ws_notify_agent_approvals on public.agent_approvals;
create trigger obserp_ws_notify_agent_approvals
  after insert or update or delete on public.agent_approvals
  for each row execute function public.obserp_notify_ws_event();
