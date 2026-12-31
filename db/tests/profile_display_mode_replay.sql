-- Administrator-only check in a disposable, fully migrated test database.
-- Run with psql -X -v ON_ERROR_STOP=1 -f db/tests/profile_display_mode_replay.sql.
begin;

\ir ../migrations/20261110120100_profile_display_mode.sql
\ir ../migrations/20261110120100_profile_display_mode.sql

create temporary table display_mode_values
  (like public.profiles including defaults including constraints);

insert into display_mode_values (id, display_mode) values
  ('10000000-0000-4000-8000-000000000001', '2d'),
  ('10000000-0000-4000-8000-000000000002', '3d'),
  ('10000000-0000-4000-8000-000000000003', null);

do $$
declare
  failed_constraint text;
begin
  assert (
    select count(*) = 1 from pg_catalog.pg_constraint
    where conrelid = 'public.profiles'::regclass
      and conname = 'profiles_display_mode_check'
  ), 'Replay must leave exactly one display-mode constraint';
  assert (select count(*) = 3 from display_mode_values),
    'Both modes and an unset preference must remain valid';
  assert has_column_privilege('authenticated', 'public.profiles', 'display_mode', 'UPDATE'),
    'The UI role needs its existing own-row RLS plus the new column grant';
  begin
    insert into display_mode_values (id, display_mode)
      values ('10000000-0000-4000-8000-000000000004', 'startup');
    raise exception 'A task profile must not be accepted as a display mode';
  exception when check_violation then
    get stacked diagnostics failed_constraint = constraint_name;
    assert failed_constraint = 'profiles_display_mode_check',
      'The display-mode constraint must reject the invalid value';
  end;
end;
$$;

rollback;
