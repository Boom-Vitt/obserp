-- Concurrent quote conversion: retries with one key, and many distinct keys,
-- end in one invoice with no FK lock deadlock. Needs the superuser (dblink).
\connect postgres
begin;
create extension if not exists pgtap with schema extensions;
create extension if not exists dblink with schema extensions;
select plan(4);
select extensions.dblink_connect('qc_setup','dbname=postgres user=postgres');
select extensions.dblink_exec('qc_setup',$fixture$
do $setup$
begin
  insert into auth.users(id,email,email_confirmed_at) values('7c000000-0000-4000-8000-000000000001','synthetic-qc-owner@example.invalid',now());
  insert into public.organizations(id,name,slug) values('7c000000-0000-4000-8000-000000000010','Synthetic conversion concurrency','synthetic-qc');
  insert into public.memberships(org_id,user_id,role) values('7c000000-0000-4000-8000-000000000010','7c000000-0000-4000-8000-000000000001','owner');
  insert into public.clients(id,org_id,name) values('7c000000-0000-4000-8000-000000000020','7c000000-0000-4000-8000-000000000010','Synthetic buyer');
  perform set_config('request.jwt.claims','{"aal":"aal1","role":"authenticated","sub":"7c000000-0000-4000-8000-000000000001"}',true);
  for n in 50..51 loop
    insert into public.quotes(id,org_id,client_id,number,discount_satang)
      values(('7c000000-0000-4000-8000-0000000000'||n)::uuid,'7c000000-0000-4000-8000-000000000010','7c000000-0000-4000-8000-000000000020','QC-'||n,1000);
    for i in 0..1 loop
      insert into public.quote_items(org_id,quote_id,description,quantity,unit_price_satang,amount_satang,position)
        values('7c000000-0000-4000-8000-000000000010',('7c000000-0000-4000-8000-0000000000'||n)::uuid,'Service '||i,1,5000,5000,i);
    end loop;
    update public.quotes set status='sent' where id=('7c000000-0000-4000-8000-0000000000'||n)::uuid;
    update public.quotes set status='accepted' where id=('7c000000-0000-4000-8000-0000000000'||n)::uuid;
  end loop;
end
$setup$;
$fixture$);

-- Twelve signed-in sessions call the command at once. Quote 50: two share one key; quote 51: twelve distinct keys.
create temporary table qc_call(conn text,quote int,sql text);
insert into qc_call select 'qc_'||n, case when n<=2 then 50 else 51 end,
  format('select public.convert_accepted_quote(%L,%L,%L)','7c000000-0000-4000-8000-000000000010',
    '7c000000-0000-4000-8000-0000000000'||case when n<=2 then 50 else 51 end,
    case when n<=2 then '7c000000-0000-4000-8000-000000000090' else '7c000000-0000-4000-8000-0000000001'||lpad(n::text,2,'0') end)
from generate_series(1,14) n;
select count(*) from (select extensions.dblink_connect(conn,'dbname=postgres user=postgres') from qc_call) c;
select count(*) from (select extensions.dblink_exec(conn,$auth$set request.jwt.claims='{"aal":"aal1","role":"authenticated","sub":"7c000000-0000-4000-8000-000000000001"}'; set role authenticated$auth$) from qc_call) c;
select count(*) from (select extensions.dblink_send_query(conn,sql) from qc_call) c;
create temporary table qc_result(quote int,id uuid);
do $$declare c record; begin
  for c in select * from qc_call loop
    insert into qc_result select c.quote,r.id from extensions.dblink_get_result(c.conn) as r(id uuid);
    perform * from extensions.dblink_get_result(c.conn) as drained(id uuid);
  end loop;
end$$;
-- Per quote: every caller returns an id (a NULL is a failed call), all the same, and that one invoice is the only one stored.
select is((select count(*)::int||' calls, '||count(id)::int||' ids, '||count(distinct id)::int||' invoice' from qc_result r where r.quote=c.quote),
  c.calls||' calls, '||c.calls||' ids, 1 invoice',c.what)
from (values(50,2,'two concurrent calls with one key all return one invoice'),
  (51,12,'twelve concurrent distinct keys all return one invoice without deadlock')) c(quote,calls,what);
select is((select array_agg(i.id) from public.invoices i where i.source_quote_id=('7c000000-0000-4000-8000-0000000000'||c.quote)::uuid),
  (select array_agg(distinct r.id) from qc_result r where r.quote=c.quote and r.id is not null),'quote '||c.quote||' stores only the returned invoice')
from (values(50),(51)) c(quote);

select count(*) from (select extensions.dblink_disconnect(conn) from qc_call) c;
select extensions.dblink_exec('qc_setup',$cleanup$
do $$begin
  -- Fixture-only rows under one synthetic workspace; tables follow their FK order.
  delete from public.audit_log where org_id='7c000000-0000-4000-8000-000000000010';
  delete from public.organizations where id='7c000000-0000-4000-8000-000000000010';
  delete from auth.users where id='7c000000-0000-4000-8000-000000000001';
end$$;
$cleanup$);
select extensions.dblink_disconnect('qc_setup');
select * from finish();
rollback;
