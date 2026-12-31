begin;
create extension if not exists pgtap with schema extensions;
select plan(4);
-- Owner decision Q6 (2026-12-11): the four role_key keys to public.roles stay single-column, because built-in roles have no org_id.
create temp table tenant_catalog_allowed(conname text) on commit drop;
insert into tenant_catalog_allowed values ('drive_shares_role_key_fkey'),('research_export_grants_role_key_fkey'),('user_roles_role_key_fkey'),('workspace_sso_default_role_key_fkey');
select is((select count(*) from pg_constraint con join pg_class child on child.oid=con.conrelid join pg_class parent on parent.oid=con.confrelid
  join pg_namespace nc on nc.oid=child.relnamespace and nc.nspname='public' join pg_namespace np on np.oid=parent.relnamespace and np.nspname='public'
  where con.contype='f' and array_length(con.conkey,1)=1
    and exists(select 1 from pg_attribute where attrelid=child.oid and attname='org_id' and not attisdropped)
    and exists(select 1 from pg_attribute where attrelid=parent.oid and attname='org_id' and not attisdropped)
    and con.conname not in (select conname from tenant_catalog_allowed)),0::bigint,'no unqualified FK between tenant-owned tables remains');
select is((select count(*) from pg_constraint con join pg_class c on c.oid=con.conrelid join pg_namespace n on n.oid=c.relnamespace
  where n.nspname='public' and con.contype='f' and array_length(con.conkey,1)>1 and not con.convalidated),0::bigint,'all composite tenant FKs validated');
select is((select count(*) from pg_constraint con join pg_class c on c.oid=con.conrelid join pg_namespace n on n.oid=c.relnamespace
  where n.nspname='public' and con.contype='f' and con.confdeltype='n' and array_length(con.conkey,1)>1
    and (con.confdelsetcols is null or exists(select 1 from pg_attribute a where a.attrelid=con.conrelid and a.attname='org_id' and a.attnum=any(con.confdelsetcols)))),0::bigint,
  'no composite tenant FK sets org_id null on delete');
-- Owner decision Q6: the 8 replaced keys exist, are validated, and lead with org_id.
select is((select count(*) from pg_constraint con join pg_class c on c.oid=con.conrelid
  where c.relnamespace='public'::regnamespace and con.contype='f' and con.convalidated
    and array_length(con.conkey,1)=2 and con.conname in ('agent_approvals_conversation_id_tenant_fkey',
    'chat_message_history_message_id_tenant_fkey','clinic_appointments_reminder_contact_id_tenant_fkey',
    'learning_courses_cover_drive_file_id_tenant_fkey','notifications_invitation_id_tenant_fkey',
    'payment_slip_corrections_slip_id_tenant_fkey','report_deliveries_schedule_id_tenant_fkey',
    'stock_lot_moves_move_id_tenant_fkey')
    and (select attname from pg_attribute where attrelid=con.conrelid and attnum=con.conkey[1])='org_id'),8::bigint,
  'the 8 tenant-to-tenant keys are composite with org_id and validated');
select * from finish();
rollback;
