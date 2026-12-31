-- Native psql fixture. Every failed assertion aborts; role assignments go through dual control.
-- Invoices follow the selected operating site like the catalogs (06340); legacy invoices stay shared.
-- Owner 1, admin 2, accountant 3 (bound to sites A and B), member 4 (reads site A only),
-- accountant 5 and tax_accountant 6 (each bound to site A only).
-- Invoice inserts stay owner/admin/accountant only, so the site-bound writer is the built-in accountant role.
\set ON_ERROR_STOP on
begin;
create function pg_temp.k(n integer) returns uuid language sql immutable as $$
  select ('63006380-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.actor(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.k(n),
    'aal','aal2','session_id',pg_temp.k(n+100))::text,true)
$$;
create function pg_temp.expect(value boolean,label text) returns text language plpgsql as $$
begin
  if value is distinct from true then raise exception 'Failed: %',label; end if;
  return 'ok - '||label;
end $$;
create function pg_temp.expect_error(statement text,code text,label text) returns text language plpgsql as $$
begin
  begin execute statement;
  exception when others then
    if sqlstate=code then return 'ok - '||label; end if;
    raise;
  end;
  raise exception 'Expected %: %',code,label;
end $$;
create function pg_temp.visible() returns text[] language sql as $$
  select coalesce(array_agg(number order by number),'{}') from public.invoices where org_id=pg_temp.k(10)
$$;
-- Runs one write, then undoes it so probes stay independent; reports its row count or error code.
create function pg_temp.rows(statement text) returns text language plpgsql as $$
declare n bigint;
begin
  execute statement;
  get diagnostics n = row_count;
  raise exception using errcode='P0099', message=n||' rows';
exception when others then
  return case sqlstate when 'P0099' then sqlerrm else 'error: '||sqlstate end;
end $$;
-- Line writes of the current actor: insert on INV-A, insert on INV-B, edit the INV-A line, edit the INV-B line.
-- Moving a line to another invoice is refused to everyone by guard_invoice_line, so it is not probed.
create function pg_temp.line_writes() returns text[] language sql as $$
  select array[
    pg_temp.rows(format('insert into public.invoice_items(org_id,invoice_id,description) values(%L,%L,''A'')',
      pg_temp.k(10),pg_temp.k(30))),
    pg_temp.rows(format('insert into public.invoice_items(org_id,invoice_id,description) values(%L,%L,''B'')',
      pg_temp.k(10),pg_temp.k(31))),
    pg_temp.rows(format('update public.invoice_items set description=''edited'' where id=%L',pg_temp.k(40))),
    pg_temp.rows(format('update public.invoice_items set description=''edited'' where id=%L',pg_temp.k(41)))]
$$;

insert into auth.users(id) select pg_temp.k(n) from generate_series(1,6) n;
insert into auth.sessions(id,user_id,created_at,updated_at)
  select pg_temp.k(n+100),pg_temp.k(n),now(),now() from generate_series(1,6) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select pg_temp.k(n+200),pg_temp.k(n),'totp','verified',now(),now() from generate_series(1,6) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.k(10),'Invoice site test','invoice-operating-site-test'),(pg_temp.k(11),'Peer','invoice-operating-site-peer');
insert into public.memberships(org_id,user_id,role)
  select pg_temp.k(10),pg_temp.k(n),(case when n=1 then 'owner' when n>=4 then 'member' else 'admin' end)::public.role_enum
  from generate_series(1,6) n;
insert into public.org_sites(org_id,site_code,name) values
  (pg_temp.k(10),'A','Site A'),(pg_temp.k(10),'B','Site B'),(pg_temp.k(11),'PEER','Peer site');
insert into public.clients(id,org_id,name) values (pg_temp.k(20),pg_temp.k(10),'Synthetic customer');
insert into public.invoices(id,org_id,client_id,number,operating_site_code) values
  (pg_temp.k(30),pg_temp.k(10),pg_temp.k(20),'INV-A','A'),(pg_temp.k(31),pg_temp.k(10),pg_temp.k(20),'INV-B','B'),
  (pg_temp.k(32),pg_temp.k(10),pg_temp.k(20),'INV-SHARED',null);
insert into public.invoice_items(id,org_id,invoice_id,description) values
  (pg_temp.k(40),pg_temp.k(10),pg_temp.k(30),'A line'),(pg_temp.k(41),pg_temp.k(10),pg_temp.k(31),'B line');

select pg_temp.expect((select count(*)=1 from public.privacy_classification where table_name='invoices'
    and column_name='operating_site_code' and classification='internal' and protection='metadata'),
  'invoice operating-site column has a privacy classification');
select pg_temp.expect_error($$insert into public.invoices(org_id,client_id,number,operating_site_code)
  values(pg_temp.k(10),pg_temp.k(20),'INV-PEER','PEER')$$,'23503','invoice site must belong to its organization');

set local role authenticated;
select pg_temp.actor(1);
select public.save_custom_role(pg_temp.k(10),null,'Site reader','Site reader','{finance:access}') as reader \gset
select public.set_member_roles(pg_temp.k(10),pg_temp.k(3),array['accountant']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(4),array[:'reader']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(5),array['accountant']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(6),array['tax_accountant']);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes)
  values(pg_temp.k(10),pg_temp.k(3),'accountant','{A,B}'),(pg_temp.k(10),pg_temp.k(4),:'reader','{A}'),
    (pg_temp.k(10),pg_temp.k(5),'accountant','{A}'),(pg_temp.k(10),pg_temp.k(6),'tax_accountant','{A}');
select pg_temp.actor(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where org_id=pg_temp.k(10);

select pg_temp.actor(1);
-- 006400: an owner or admin without a binding passes every site leg, as for catalogs (the kernel list still shows it shared only).
select pg_temp.expect(pg_temp.visible()=array['INV-A','INV-B','INV-SHARED'],'unbound owner reads every site');
select public.select_operating_site(pg_temp.k(10),'B');
select pg_temp.expect(pg_temp.visible()=array['INV-B'],'an owner explicitly viewing B sees only B invoices');
select pg_temp.expect((select count(*)=1 from public.invoice_items where org_id=pg_temp.k(10)), 'detail follows selected invoice');
select public.select_operating_site(pg_temp.k(10),null);
select pg_temp.expect(pg_temp.visible()=array['INV-A','INV-B','INV-SHARED'],'all restores all granted invoices');
insert into public.invoices(org_id,client_id,number) values(pg_temp.k(10),pg_temp.k(20),'INV-LEGACY');
select pg_temp.expect((select operating_site_code is null from public.invoices where number='INV-LEGACY'),
  'an unbound writer still creates shared invoices');

-- Owner rule 2026-12-10 (item 184, 20261231098940): a branch-bound finance reader sees only its own sites, so not
-- shared (site-less) invoices; only owner, admin, grp_cfo and unbound finance staff read those.
select pg_temp.actor(3);
select pg_temp.expect(pg_temp.visible()=array['INV-A','INV-B'],'no selection shows both signed sites, not shared rows');
select public.select_operating_site(pg_temp.k(10),'A');
select pg_temp.expect(pg_temp.visible()=array['INV-A'],'selected A sees only A');
insert into public.invoices(org_id,client_id,number) values(pg_temp.k(10),pg_temp.k(20),'INV-NEW');
select pg_temp.expect((select operating_site_code='A' from public.invoices where number='INV-NEW'),
  'a new invoice is stamped with the selected site');
select pg_temp.expect_error($$insert into public.invoices(org_id,client_id,number,operating_site_code)
  values(pg_temp.k(10),pg_temp.k(20),'INV-OTHER','B')$$,'42501','selected A rejects an explicit B invoice');
select pg_temp.expect_error($$update public.invoices set operating_site_code='B' where number='INV-A'$$,
  '42501','retagging to an unselected site fails');
select public.select_operating_site(pg_temp.k(10),'B');
select pg_temp.expect(pg_temp.visible()=array['INV-B'],'selected B sees only B');

select pg_temp.actor(4);
select pg_temp.expect(pg_temp.visible()=array['INV-A','INV-NEW'],'sole signed site A applies without saving');

-- Owner rule 2026-12-10 and item 270 (20261231099800): a line follows its invoice's site, so a branch-bound finance
-- user cannot add or edit a line of another branch's invoice; the unbound owner and admin write on both.
select pg_temp.actor(5);
select pg_temp.expect(pg_temp.line_writes()='{1 rows,error: 42501,1 rows,0 rows}',
  'site-A accountant writes lines only on INV-A: '||pg_temp.line_writes()::text);
select pg_temp.actor(6);
select pg_temp.expect(pg_temp.line_writes()='{1 rows,error: 42501,1 rows,0 rows}',
  'site-A tax_accountant writes lines only on INV-A: '||pg_temp.line_writes()::text);
select pg_temp.actor(1);
select pg_temp.expect(pg_temp.line_writes()='{1 rows,1 rows,1 rows,1 rows}',
  'unbound owner writes lines on INV-A and INV-B: '||pg_temp.line_writes()::text);
select pg_temp.actor(2);
select pg_temp.expect(pg_temp.line_writes()='{1 rows,1 rows,1 rows,1 rows}',
  'unbound admin writes lines on INV-A and INV-B: '||pg_temp.line_writes()::text);
rollback;
