-- Bundle installs run seed.sql as the database superuser (postgres or boombignose).
-- seed.sql clears request.jwt.claims after issuing invoices, so a later activity
-- insert must not require a JWT member. The previous trigger only trusted the
-- role names postgres and service_role, so boombignose called
-- record_activity_assignees and failed with "Workspace membership required".
create or replace function private.sync_activity_record()
returns trigger language plpgsql set search_path='' as $$
declare legacy_changed boolean := false; target_changed boolean := true; deal_client uuid;
  admin boolean := false;
begin
  if tg_op='UPDATE' then
    target_changed := (new.record_type,new.record_id) is distinct from (old.record_type,old.record_id);
    legacy_changed := not target_changed and (new.client_id,new.deal_id) is distinct from (old.client_id,old.deal_id);
  end if;
  if (new.record_type is null and new.record_id is null) or legacy_changed then
    new.record_type := case when new.deal_id is not null then 'deal'::public.record_type when new.client_id is not null then 'client'::public.record_type end;
    new.record_id := coalesce(new.deal_id,new.client_id);
    target_changed := true;
  end if;
  if (new.record_type is null) <> (new.record_id is null) then raise exception 'Record type and id must be supplied together'; end if;
  if tg_op='INSERT' and new.record_id is not null then
    if (new.deal_id is not null and (new.record_type<>'deal' or new.record_id<>new.deal_id))
      or (new.record_type='client' and new.client_id is not null and new.client_id<>new.record_id)
      or (new.record_type not in ('client','deal') and new.client_id is not null) then
      raise exception 'Conflicting activity record links';
    end if;
    if new.record_type='deal' and new.client_id is not null and not exists(
      select 1 from public.deals where org_id=new.org_id and id=new.record_id and client_id=new.client_id
    ) then raise exception 'Conflicting activity record links'; end if;
  end if;
  if target_changed and new.record_id is not null then
    if not private.record_exists(new.org_id,new.record_type,new.record_id) then raise exception 'Record not found in workspace'; end if;
    if new.record_type='deal' then
      select client_id into deal_client from public.deals where org_id=new.org_id and id=new.record_id;
      new.deal_id := new.record_id;
      new.client_id := deal_client;
    elsif new.record_type='client' then
      new.client_id := new.record_id; new.deal_id := null;
    else
      new.client_id := null; new.deal_id := null;
    end if;
  end if;
  if new.owner is not null and (tg_op='INSERT' or new.owner is distinct from old.owner) then
    select current_user in ('postgres','service_role','boombignose')
      or rolsuper or rolbypassrls into admin
    from pg_catalog.pg_roles where rolname = current_user;
    if coalesce(admin, false) then
      if not exists(select 1 from public.memberships where org_id=new.org_id and user_id=new.owner) then raise exception 'Assignee not found in workspace'; end if;
    elsif not exists(select 1 from public.record_activity_assignees(new.org_id) where user_id=new.owner) then
      raise exception 'Assignee not found in workspace';
    end if;
  end if;
  if tg_op='INSERT' then
    new.completed_at := case when new.done then now() end;
  elsif new.done is distinct from old.done then
    new.completed_at := case when new.done then now() end;
  else
    new.completed_at := old.completed_at;
  end if;
  return new;
end;
$$;
