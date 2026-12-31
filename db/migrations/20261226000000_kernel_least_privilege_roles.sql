-- Goal-0 least-privilege runtime database roles for native obserpd services.
-- Creates non-login, non-inheriting, non-superuser, NOBYPASSRLS roles with
-- zero default schema or public/anon table privileges.
do $$
begin
  if not exists (select 1 from pg_roles where rolname = 'boombignose_preauth') then
    create role boombignose_preauth nologin noinherit nosuperuser nocreatedb nocreaterole noreplication nobypassrls;
  elsif exists (
    select 1 from pg_roles
    where rolname = 'boombignose_preauth'
      and (rolcanlogin or rolsuper or rolcreatedb or rolcreaterole or rolreplication or rolbypassrls or rolinherit)
  ) then
    raise exception 'boombignose_preauth must remain a locked non-privileged role';
  end if;

  if not exists (select 1 from pg_roles where rolname = 'boombignose_scheduler') then
    create role boombignose_scheduler nologin noinherit nosuperuser nocreatedb nocreaterole noreplication nobypassrls;
  elsif exists (
    select 1 from pg_roles
    where rolname = 'boombignose_scheduler'
      and (rolcanlogin or rolsuper or rolcreatedb or rolcreaterole or rolreplication or rolbypassrls or rolinherit)
  ) then
    raise exception 'boombignose_scheduler must remain a locked non-privileged role';
  end if;
end
$$;

revoke all on schema public from boombignose_preauth, boombignose_scheduler;
