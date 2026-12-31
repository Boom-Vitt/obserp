-- Account segment chosen at signup: sme | startup (Organization) | individual.
-- It decides feature access (lib/entitlements.ts), so a signed-in account cannot change
-- a chosen segment: the guard trigger below refuses it whatever the table grants are.
-- It is written by the signup trigger, or once by set_account_segment while still NULL.
-- Safe to replay.
alter table public.profiles add column if not exists segment text;
do $$
begin
  if not exists (
    select 1 from pg_catalog.pg_constraint
    where conrelid = 'public.profiles'::regclass and conname = 'profiles_segment_check'
  ) then
    alter table public.profiles add constraint profiles_segment_check
      check (segment in ('sme', 'startup', 'individual'));
  end if;
end;
$$;
comment on column public.profiles.segment is 'Account segment chosen at signup; decides feature access. NULL = not chosen yet (onboarding asks once).';

-- Hosted stacks grant authenticated UPDATE on the whole table, so a column grant is not enough.
-- Service-role and migration sessions carry no auth.uid() and may correct a segment.
create or replace function private.guard_profile_segment()
returns trigger
language plpgsql
set search_path = ''
as $$
begin
  if old.segment is not null and new.segment is distinct from old.segment and (select auth.uid()) is not null then
    raise exception 'Account segment cannot be changed' using errcode = '42501';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_profile_segment() from public, anon, authenticated;
drop trigger if exists guard_profile_segment on public.profiles;
create trigger guard_profile_segment
  before update of segment on public.profiles
  for each row execute function private.guard_profile_segment();

-- Signup passes the choice as user metadata; anything else is stored as NULL.
create or replace function public.handle_new_user()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
begin
  insert into public.profiles (id, full_name, segment)
  values (
    new.id,
    coalesce(new.raw_user_meta_data ->> 'full_name', new.email),
    case when new.raw_user_meta_data ->> 'segment' in ('sme', 'startup', 'individual')
      then new.raw_user_meta_data ->> 'segment' end
  )
  on conflict (id) do nothing;
  return new;
end;
$$;

-- Accounts created before this column pick once. A chosen segment never changes here.
create or replace function public.set_account_segment(p_segment text)
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
begin
  if (select auth.uid()) is null then
    raise exception 'Sign in required' using errcode = '42501';
  end if;
  if p_segment is null or p_segment not in ('sme', 'startup', 'individual') then
    raise exception 'Invalid segment' using errcode = '22023';
  end if;
  update public.profiles set segment = p_segment
  where id = (select auth.uid()) and segment is null;
  return found;
end;
$$;
revoke all on function public.set_account_segment(text) from public, anon;
grant execute on function public.set_account_segment(text) to authenticated;
