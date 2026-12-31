-- private.swap_tenant_fkey (20261231099300) on a scratch parent/child pair: a cross-workspace row keeps the old key,
-- leaves the new key NOT VALID and loses nothing; clean data validates and drops the old key; a rerun changes nothing.
begin;
create extension if not exists pgtap with schema extensions;
select plan(9);

create table public.zz_swap_parent(org_id uuid not null, id uuid primary key, unique (org_id, id));
create table public.zz_swap_child(id int primary key, org_id uuid not null,
  parent_id uuid constraint zz_swap_child_parent_id_fkey references public.zz_swap_parent(id));
insert into public.zz_swap_parent values
  ('00000000-0000-4000-8000-00000000000a','00000000-0000-4000-8000-0000000000a1'),
  ('00000000-0000-4000-8000-00000000000b','00000000-0000-4000-8000-0000000000b1');
insert into public.zz_swap_child values
  (1,'00000000-0000-4000-8000-00000000000a','00000000-0000-4000-8000-0000000000a1'),
  (2,'00000000-0000-4000-8000-00000000000a','00000000-0000-4000-8000-0000000000b1');

create function pg_temp.has_con(p_name text, p_validated boolean) returns boolean language sql as $$
  select exists(select 1 from pg_constraint where conrelid='public.zz_swap_child'::regclass and conname=p_name
    and (p_validated is null or convalidated=p_validated)) $$;

select is(private.swap_tenant_fkey('zz_swap_child','parent_id','zz_swap_parent','','zz_swap_child_parent_id_fkey'),
  1::bigint, 'one cross-workspace row is counted and reported');
select ok(pg_temp.has_con('zz_swap_child_parent_id_fkey',true), 'the old key stays when a row mismatches');
select ok(pg_temp.has_con('zz_swap_child_parent_id_tenant_fkey',false), 'the new key is left NOT VALID');
select is((select count(*) from public.zz_swap_child), 2::bigint, 'no row is lost');
select throws_ok($$insert into public.zz_swap_child values
  (3,'00000000-0000-4000-8000-00000000000a','00000000-0000-4000-8000-0000000000b1')$$,
  '23503', null, 'the NOT VALID key still refuses a new cross-workspace row');

update public.zz_swap_child set org_id='00000000-0000-4000-8000-00000000000b' where id=2;
select is(private.swap_tenant_fkey('zz_swap_child','parent_id','zz_swap_parent','','zz_swap_child_parent_id_fkey'),
  0::bigint, 'clean data counts zero');
select ok(pg_temp.has_con('zz_swap_child_parent_id_tenant_fkey',true) and not pg_temp.has_con('zz_swap_child_parent_id_fkey',null),
  'clean data validates the new key and drops the old one');
select lives_ok($$select private.swap_tenant_fkey('zz_swap_child','parent_id','zz_swap_parent','','zz_swap_child_parent_id_fkey')$$,
  'a second run succeeds');
select ok(pg_temp.has_con('zz_swap_child_parent_id_tenant_fkey',true)
  and exists(select 1 from pg_indexes where indexname='zz_swap_child_org_id_parent_id_fk_idx'),
  'the rerun keeps the validated key and its leading index');

select * from finish();
rollback;
