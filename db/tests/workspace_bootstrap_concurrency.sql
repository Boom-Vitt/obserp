-- Community bootstrap under a race: two simultaneous provisioning calls from the first account, which
-- already owns the installation's workspace, are both refused and commit no second workspace.
-- Needs the superuser (dblink); the fixture is committed, and removed and the bootstrap row restored at the end.
\connect postgres
begin;
create extension if not exists pgtap with schema extensions;
create extension if not exists dblink with schema extensions;
select plan(3);
select extensions.dblink_connect('wb_setup','dbname=postgres user=postgres');
create temporary table wb_before as select first_signup_user_id from private.installation_bootstrap where singleton;
select extensions.dblink_exec('wb_setup',$fixture$
do $setup$
begin
  insert into auth.users(id,email,email_confirmed_at) values('7b000000-0000-4000-8000-000000000001','synthetic-wb-owner@example.invalid',now());
  insert into public.organizations(id,name,slug) values('7b000000-0000-4000-8000-000000000010','Synthetic bootstrap race','synthetic-wb');
  insert into public.memberships(org_id,user_id,role) values('7b000000-0000-4000-8000-000000000010','7b000000-0000-4000-8000-000000000001','owner');
  update private.installation_bootstrap set first_signup_user_id='7b000000-0000-4000-8000-000000000001' where singleton;
end
$setup$;
$fixture$);

-- Each session turns a refusal into text, so both outcomes come back as rows.
create temporary table wb_call(conn text,key uuid);
insert into wb_call values('wb_1','7b000000-0000-4000-8000-000000000091'),('wb_2','7b000000-0000-4000-8000-000000000092');
select count(*) from (select extensions.dblink_connect(conn,'dbname=postgres user=postgres') from wb_call) c;
select count(*) from (select extensions.dblink_exec(conn,$try$
create function pg_temp.wb_try(k uuid) returns text language plpgsql as $$
begin
  return public.provision_workspace('Synthetic race workspace',k)::text;
exception when others then return 'refused: '||sqlerrm;
end $$;
grant execute on function pg_temp.wb_try(uuid) to authenticated;
set request.jwt.claims='{"aal":"aal1","role":"authenticated","sub":"7b000000-0000-4000-8000-000000000001"}';
set role authenticated$try$) from wb_call) c;
select count(*) from (select extensions.dblink_send_query(conn,format('select pg_temp.wb_try(%L)',key)) from wb_call) c;
create temporary table wb_result(result text);
do $$declare c record; begin
  for c in select * from wb_call loop
    insert into wb_result select r.result from extensions.dblink_get_result(c.conn) as r(result text);
    perform * from extensions.dblink_get_result(c.conn) as drained(result text);
  end loop;
end$$;
select is((select count(*)::int from wb_result where result like 'refused: This installation already has a workspace.%'),2,
  'both simultaneous calls are refused because the workspace exists');
select is((select count(*)::int from public.organizations where name='Synthetic race workspace'),0,'the race commits no second workspace');
select is((select count(*)::int from public.memberships where user_id='7b000000-0000-4000-8000-000000000001'),1,'the first account keeps only its workspace membership');

select count(*) from (select extensions.dblink_disconnect(conn) from wb_call) c;
select extensions.dblink_exec('wb_setup',format($cleanup$
do $$begin
  -- Fixture-only rows, with any workspace a broken race created for the fixture account; the bootstrap row returns to its value before the test.
  update private.installation_bootstrap set first_signup_user_id=%L where singleton;
  delete from public.workspace_requests where user_id='7b000000-0000-4000-8000-000000000001';
  delete from public.audit_log where org_id in (select org_id from public.memberships where user_id='7b000000-0000-4000-8000-000000000001');
  delete from public.organizations where id in (select org_id from public.memberships where user_id='7b000000-0000-4000-8000-000000000001');
  delete from auth.users where id='7b000000-0000-4000-8000-000000000001';
end$$;
$cleanup$,(select first_signup_user_id from wb_before)));
select extensions.dblink_disconnect('wb_setup');
select * from finish();
rollback;
