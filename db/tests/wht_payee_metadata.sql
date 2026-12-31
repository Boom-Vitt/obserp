begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.wp_id(n integer) returns uuid language sql immutable as $$
  select ('c3130000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
insert into auth.users(id) values (pg_temp.wp_id(1)), (pg_temp.wp_id(2)), (pg_temp.wp_id(3));
insert into public.organizations(id,name,slug) values
  (pg_temp.wp_id(10),'Synthetic WHT metadata','synthetic-wht-metadata'),
  (pg_temp.wp_id(11),'Synthetic WHT metadata other','synthetic-wht-metadata-other');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.wp_id(10),pg_temp.wp_id(1),'owner'),
  (pg_temp.wp_id(10),pg_temp.wp_id(2),'accountant'),
  (pg_temp.wp_id(11),pg_temp.wp_id(3),'owner');
insert into public.vendors(id,org_id,name) values (pg_temp.wp_id(20),pg_temp.wp_id(10),'Synthetic legacy vendor');

select is((select tax_first_name from public.vendors where id=pg_temp.wp_id(20)),null::text,'legacy names are not parsed or backfilled');
select is((select branch_code from public.vendors where id=pg_temp.wp_id(20)),null::text,'unknown branch stays unknown');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.wp_id(1))::text,true);
set local role authenticated;
select lives_ok($$update public.vendors set tax_title='นาย',tax_first_name='ชื่อ มีเว้นวรรค',tax_middle_name='กลาง',tax_last_name='ตัวอย่าง',branch_code='00007' where id=pg_temp.wp_id(20)$$,'owner saves explicit name parts and a branch');
select is((select name from public.vendors where id=pg_temp.wp_id(20)),'Synthetic legacy vendor','display name is preserved');
select is((select tax_first_name from public.vendors where id=pg_temp.wp_id(20)),'ชื่อ มีเว้นวรรค','given name is not split on spaces');
select throws_ok($$update public.vendors set branch_code='7' where id=pg_temp.wp_id(20)$$,'23514',null,'short branch rejected by database');
select throws_ok($$update public.vendors set branch_code='000007' where id=pg_temp.wp_id(20)$$,'23514',null,'six-digit branch rejected for this profile');
select throws_ok($$update public.vendors set tax_title=repeat('a',61) where id=pg_temp.wp_id(20)$$,'23514',null,'oversize title rejected by database');
reset role;

select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.wp_id(2))::text,true);
set local role authenticated;
update public.vendors set tax_last_name='Unauthorized' where id=pg_temp.wp_id(20);
reset role;
select is((select tax_last_name from public.vendors where id=pg_temp.wp_id(20)),'ตัวอย่าง','accountant cannot change payee metadata');

select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.wp_id(3))::text,true);
set local role authenticated;
select is((select count(*)::integer from public.vendors where id=pg_temp.wp_id(20)),0,'another organization cannot read the payee');
update public.vendors set tax_last_name='Foreign' where id=pg_temp.wp_id(20);
reset role;
select is((select tax_last_name from public.vendors where id=pg_temp.wp_id(20)),'ตัวอย่าง','another organization cannot change payee metadata');
select is((select count(*)::integer from public.privacy_classification where table_name='vendors' and column_name in ('tax_title','tax_first_name','tax_middle_name','tax_last_name','branch_code')),5,'new metadata is in the privacy catalog');
select * from finish();
rollback;
