-- Tenant boundaries, workspace bootstrap, invitations and quote conversion as a
-- signed-in user. Ported from the supabase-js tenant-security.api.test.mjs;
-- the concurrent conversion checks live in quote_conversion_concurrency.sql.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.ts_id(n integer) returns uuid language sql immutable as $$
  select ('7e000000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.ts_as(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('aal','aal1','role','authenticated','sub',pg_temp.ts_id(n))::text,true);
$$;
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.ts_id(1),'synthetic-ts-owner@example.invalid',now()),
  (pg_temp.ts_id(2),'synthetic-ts-member@example.invalid',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.ts_id(10),'Synthetic security fixture','synthetic-ts-a'),
  (pg_temp.ts_id(11),'Synthetic security fixture','synthetic-ts-b');
-- Both users belong to both workspaces, so only the tenant links can stop a cross-org write.
insert into public.memberships(org_id,user_id,role)
  select o,u,r from (values(pg_temp.ts_id(1),'owner'::public.role_enum),(pg_temp.ts_id(2),'member')) v(u,r), unnest(array[pg_temp.ts_id(10),pg_temp.ts_id(11)]) o;
insert into public.clients(id,org_id,name,portal_token,portal_enabled) values
  (pg_temp.ts_id(20),pg_temp.ts_id(10),'Synthetic customer',repeat('7e',32),true),
  (pg_temp.ts_id(21),pg_temp.ts_id(11),'Other workspace',null,false),
  (pg_temp.ts_id(22),pg_temp.ts_id(10),'Protected client',null,false),
  (pg_temp.ts_id(23),pg_temp.ts_id(10),'Temporary parent',null,false),
  (pg_temp.ts_id(24),pg_temp.ts_id(10),'Wrong commercial customer',null,false);
insert into public.projects(id,org_id,client_id,name) values
  (pg_temp.ts_id(30),pg_temp.ts_id(11),pg_temp.ts_id(21),'Foreign project'),
  (pg_temp.ts_id(31),pg_temp.ts_id(10),pg_temp.ts_id(23),'Keep project');
insert into public.deals(id,org_id,client_id,title) values(pg_temp.ts_id(32),pg_temp.ts_id(11),pg_temp.ts_id(21),'Foreign deal');

-- Owner creates an accepted quote with two 50.00 lines and a 10.00 discount.
create function pg_temp.ts_quote(n integer,accept_it boolean default true) returns uuid language plpgsql as $$
declare q uuid:=pg_temp.ts_id(n);
begin
  insert into public.quotes(id,org_id,client_id,number,discount_satang) values(q,pg_temp.ts_id(10),pg_temp.ts_id(20),'TS-'||n,1000);
  for i in 0..1 loop
    insert into public.quote_items(org_id,quote_id,description,quantity,unit_price_satang,amount_satang,position)
      values(pg_temp.ts_id(10),q,'Service '||i,1,5000,5000,i);
  end loop;
  if accept_it then
    update public.quotes set status='sent' where id=q;
    update public.quotes set status='accepted' where id=q;
  end if;
  return q;
end $$;
create function pg_temp.ts_convert(q integer,k integer) returns uuid language sql as $$
  select public.convert_accepted_quote(pg_temp.ts_id(10),pg_temp.ts_id(q),pg_temp.ts_id(k));
$$;
create function pg_temp.ts_delete_client(n integer) returns integer language sql as $$
  with d as (delete from public.clients where id=pg_temp.ts_id(n) returning 1) select count(*)::int from d;
$$;
-- Reopens the invitation with a past expiry; RLS hides the row from a caller who may not write it, so it returns 0.
create function pg_temp.ts_expire_invitation() returns integer language sql as $$
  with u as (update public.invitations set token='ts-expired',status='pending',accepted_by=null,expires_at='2000-01-01'
    where id=pg_temp.ts_id(40) returning 1) select count(*)::int from u;
$$;
grant execute on all functions in schema pg_temp to authenticated;
create temporary table ts_result(name text primary key,id uuid);
grant all on ts_result to authenticated;

set local role authenticated;

-- Protected deletion, invitations and settings need more than the member role.
select pg_temp.ts_as(2);
select is(pg_temp.ts_delete_client(22),0,'a member deletes no client');
select throws_ok($$insert into public.invitations(org_id,email,token) values(pg_temp.ts_id(10),'test@example.invalid','ts-member-invite')$$,'42501',null,'a member cannot invite');
select throws_ok($$insert into public.org_settings(org_id,cash_balance_satang) values(pg_temp.ts_id(10),123)$$,'42501',null,'a member cannot write workspace settings');
select pg_temp.ts_as(1);
select is(pg_temp.ts_delete_client(22),1,'the owner deletes the client');
-- The same invitation write as the owner, through RLS, so a rule that blocks every writer cannot pass the member check above.
-- Workspace settings have no direct write for any signed-in role (table grants); they change only through commands.
select lives_ok($$insert into public.invitations(id,org_id,email,role,token,expires_at) values(pg_temp.ts_id(40),pg_temp.ts_id(10),'synthetic-ts-member@example.invalid','admin','ts-invite-'||pg_temp.ts_id(40),'2099-01-01')$$,'the owner invites an admin');

-- Every parent link stays inside the row's workspace, even for a member of both.
select throws_ok(format('insert into public.%I(org_id,%s) values(%L,%s)',t,cols,pg_temp.ts_id(10),vals),code,msg,t||' rejects a parent from another workspace')
from (values
  ('contacts','client_id,name',format('%L,%L',pg_temp.ts_id(21),'Cross org'),'42501',null),
  ('deals','client_id,title',format('%L,%L',pg_temp.ts_id(21),'Cross org'),'42501',null),
  ('activities','deal_id,body',format('%L,%L',pg_temp.ts_id(32),'Cross org'),'P0001','Record not found in workspace'),
  ('projects','client_id,name',format('%L,%L',pg_temp.ts_id(21),'Cross org'),'23503',null),
  ('project_tasks','project_id,title',format('%L,%L',pg_temp.ts_id(30),'Cross org'),'23503',null),
  ('milestones','project_id,title',format('%L,%L',pg_temp.ts_id(30),'Cross org'),'23503',null),
  ('quotes','client_id,number',format('%L,%L',pg_temp.ts_id(21),'TS-CROSS'),'P0001','Credit status unavailable. Please retry.'),
  ('subscriptions','client_id,name,amount_satang',format('%L,%L,101',pg_temp.ts_id(21),'TS-CROSS'),'23503',null),
  ('invoices','client_id,project_id,number',format('%L,%L,%L',pg_temp.ts_id(20),pg_temp.ts_id(30),'TS-CROSS'),'P0001','Invoice and project customer must match')
) c(t,cols,vals,code,msg);
select throws_ok($$update public.clients set org_id=pg_temp.ts_id(11) where id=pg_temp.ts_id(20)$$,'P0001','Tenant and record identity are immutable','a row cannot move to another workspace');

-- ON DELETE SET NULL clears only the parent link, never the tenant.
delete from public.clients where id=pg_temp.ts_id(23);
select is((select org_id::text||':'||coalesce(client_id::text,'null') from public.projects where id=pg_temp.ts_id(31)),pg_temp.ts_id(10)::text||':null','a project keeps its workspace when its client goes');

-- Community bootstrap: one workspace per installation, signed-in only. Two simultaneous calls: workspace_bootstrap_concurrency.sql.
reset role;
update private.installation_bootstrap set first_signup_user_id=pg_temp.ts_id(1) where singleton;
set local role anon;
select throws_ok($$select public.provision_workspace('New workspace',gen_random_uuid())$$,'42501',null,'anon cannot provision a workspace');
set local role authenticated;
select throws_like($$select public.provision_workspace('New workspace',gen_random_uuid())$$,'%already has a workspace%','the first account cannot open a second workspace');

-- Invitations go only to their recipient, and a retry keeps the existing role.
select throws_like($$select public.accept_workspace_invitation('ts-invite-'||pg_temp.ts_id(40))$$,'%unavailable for this recipient%','another account cannot accept the invitation');
select pg_temp.ts_as(2);
select is(public.accept_workspace_invitation('ts-invite-'||pg_temp.ts_id(40)),pg_temp.ts_id(10),'the recipient accepts');
select is(public.accept_workspace_invitation('ts-invite-'||pg_temp.ts_id(40)),pg_temp.ts_id(10),'a retry returns the same workspace');
reset role;
select is((select role::text from public.memberships where org_id=pg_temp.ts_id(10) and user_id=pg_temp.ts_id(2)),'member','an existing member keeps their role');
set local role authenticated;
select is(pg_temp.ts_expire_invitation(),0,'a member cannot reopen an invitation');
select pg_temp.ts_as(1);
select is(pg_temp.ts_expire_invitation(),1,'the owner reopens the invitation with a past expiry');
select pg_temp.ts_as(2);
select throws_like($$select public.accept_workspace_invitation('ts-expired')$$,'%expired or revoked%','an expired invitation is refused');

-- An accepted service quote converts once into a linked project, milestone and discounted invoice.
select pg_temp.ts_as(1);
select pg_temp.ts_quote(50);
select pg_temp.ts_as(2);
select throws_ok($$select pg_temp.ts_convert(50,90)$$,'P0001','Only owners and admins may convert quotes','a member cannot convert a quote');
select pg_temp.ts_as(1);
insert into ts_result values('first',pg_temp.ts_convert(50,90));
select is(pg_temp.ts_convert(50,90),(select id from ts_result where name='first'),'the same key returns the same invoice');
select is((select amount_satang||'/'||discount_satang from public.invoices i join ts_result r on r.id=i.id),'9000/1000','the invoice carries the quote discount');
select ok((select source_quote_id=pg_temp.ts_id(50) and project_id is not null and source_milestone_id is not null from public.invoices i join ts_result r on r.id=i.id),'the invoice links its quote, project and milestone');
select is((select count(*)::int from public.invoice_items i join ts_result r on r.id=i.invoice_id),2,'both quote lines become invoice lines');
select is((select count(*)::int from public.projects where source_quote_id=pg_temp.ts_id(50)),1,'one source project');
select is((select count(*)::int from public.milestones where source_quote_id=pg_temp.ts_id(50)),1,'one source milestone');
select is(pg_temp.ts_convert(50,91),(select id from ts_result where name='first'),'a new key returns the existing conversion');
select throws_ok($$insert into public.quote_items(org_id,quote_id,description,unit_price_satang,quantity,amount_satang) values(pg_temp.ts_id(10),pg_temp.ts_id(50),'Alter agreement',1,1,1)$$,'P0001','Agreement lines are frozen','a converted agreement is locked');

-- Drafts and a reused key with another payload are refused.
select pg_temp.ts_quote(51,false);
select throws_ok($$select pg_temp.ts_convert(51,92)$$,'P0001','Accepted quote required','a draft cannot convert');
select pg_temp.ts_quote(52);
select lives_ok($$select pg_temp.ts_convert(52,93)$$,'an accepted quote converts');
select throws_ok($$select pg_temp.ts_convert(51,93)$$,'P0001','Idempotency conflict','a key cannot be reused for another quote');

-- Conversion state and source links come only from the command.
select pg_temp.ts_quote(53);
select throws_ok($$update public.quotes set status='converted' where id=pg_temp.ts_id(53)$$,'P0001','Invalid quote transition','status converted cannot be forged');
select throws_ok($$insert into public.projects(org_id,client_id,name,source_quote_id) values(pg_temp.ts_id(10),pg_temp.ts_id(20),'Forged source',pg_temp.ts_id(53))$$,'P0001','Source links require the transaction command','a source-linked project cannot be forged');

-- A converted project's customer is fixed.
select pg_temp.ts_quote(54);
insert into ts_result values('fixed',pg_temp.ts_convert(54,94));
select throws_ok($$update public.projects set client_id=pg_temp.ts_id(24) where id=(select project_id from public.invoices i join ts_result r on r.id=i.id and r.name='fixed')$$,'P0001','Contracted project customer is frozen','the converted project keeps its customer');

reset role;
select * from finish();
rollback;
