begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into auth.users(id) select ('f3525000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid from generate_series(1,7) n;
insert into public.organizations(id,name,slug) values
 ('f3525000-0000-4000-8000-000000000010','Synthetic settings A','synthetic-settings-a'),
 ('f3525000-0000-4000-8000-000000000020','Synthetic settings B','synthetic-settings-b'),
 ('f3525000-0000-4000-8000-000000000030','Synthetic settings without row','synthetic-settings-empty');
insert into public.memberships(org_id,user_id,role) values
 ('f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000001','owner'),
 ('f3525000-0000-4000-8000-000000000030','f3525000-0000-4000-8000-000000000001','owner'),
 ('f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000002','member'),
 ('f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000003','member'),
 ('f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000004','accountant'),
 ('f3525000-0000-4000-8000-000000000020','f3525000-0000-4000-8000-000000000005','owner'),
 ('f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000006','member'),
 ('f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000007','admin');
insert into public.roles(key,name_en,name_th,base_role,position,org_id) values
 ('custom_f35250000000','Synthetic empty','Synthetic empty','member',99,'f3525000-0000-4000-8000-000000000010');
delete from public.user_roles where user_id in ('f3525000-0000-4000-8000-000000000002','f3525000-0000-4000-8000-000000000003','f3525000-0000-4000-8000-000000000006');
insert into public.user_roles(org_id,user_id,role_key) values
 ('f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000002','sales'),
 ('f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000003','telesale'),
 ('f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000006','custom_f35250000000');
insert into public.org_settings(org_id,cash_balance_satang,monthly_burn_satang,legal_name) values
 ('f3525000-0000-4000-8000-000000000010',135700,2500,'Synthetic safe seller'),
 ('f3525000-0000-4000-8000-000000000020',315700,4500,'Synthetic other seller');

create function pg_temp.settings_actor(n integer,assurance text default 'aal1') returns void language sql as $$
 select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal',assurance,
   'sub','f3525000-0000-4000-8000-'||lpad(n::text,12,'0'))::text,true);
$$;
grant execute on function pg_temp.settings_actor(integer,text) to authenticated;

select ok(not has_column_privilege('authenticated','public.org_settings','cash_balance_satang','SELECT'),'authenticated role has no effective raw cash grant');
select ok(not has_column_privilege('authenticated','public.org_settings','monthly_burn_satang','SELECT'),'authenticated role has no effective raw burn grant');
select ok(has_column_privilege('authenticated','public.org_settings','legal_name','SELECT'),'shared legal metadata keeps its column grant');
select ok(not has_column_privilege('authenticated','public.org_settings','cash_balance_satang','INSERT'),'authenticated role has no effective raw cash insert grant');
select ok(not has_column_privilege('authenticated','public.org_settings','monthly_burn_satang','UPDATE'),'authenticated role has no effective raw burn update grant');
select ok(not has_function_privilege('anon','public.read_financial_settings(uuid)','EXECUTE'),'anonymous cannot call the finance reader');
select ok(not has_function_privilege('service_role','public.update_financial_settings(uuid,text,bigint,bigint)','EXECUTE'),'interactive writer is not a machine-role command');

select pg_temp.settings_actor(2);
set local role authenticated;
select throws_ok($$select cash_balance_satang from public.org_settings where org_id='f3525000-0000-4000-8000-000000000010'$$,'42501',null,'sales cannot select raw cash');
select throws_ok($$select monthly_burn_satang from public.org_settings where org_id='f3525000-0000-4000-8000-000000000010'$$,'42501',null,'sales cannot select raw burn');
select throws_ok($$select * from public.org_settings where org_id='f3525000-0000-4000-8000-000000000010'$$,'42501',null,'a generic whole-row reader cannot reveal money');
select is((select legal_name from public.org_settings where org_id='f3525000-0000-4000-8000-000000000010'),'Synthetic safe seller','sales still reads safe metadata');
select is((select data_access_log_scope from public.org_settings where org_id='f3525000-0000-4000-8000-000000000010'),'sensitive','sales reads the actual shared access-log scope without finance');
select throws_ok($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,'42501','Finance access required','sales cannot invoke the scoped finance reader');
select throws_ok($$select public.assistant_finance_snapshot('f3525000-0000-4000-8000-000000000010')$$,'42501','Finance access required','assistant snapshot cannot bypass the finance settings gate');
select pg_temp.settings_actor(3);
select throws_ok($$select cash_balance_satang,monthly_burn_satang from public.org_settings where org_id='f3525000-0000-4000-8000-000000000010'$$,'42501',null,'telesale cannot select raw financial columns');
select is((select legal_name from public.org_settings where org_id='f3525000-0000-4000-8000-000000000010'),'Synthetic safe seller','telesale keeps safe shared metadata');
select is((select data_access_log_scope from public.org_settings where org_id='f3525000-0000-4000-8000-000000000010'),'sensitive','telesale reads the actual shared access-log scope without finance');
select throws_ok($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,'42501','Finance access required','telesale cannot call the finance reader');
select set_config('request.jwt.claims','{"role":"service_role","aal":"aal2","sub":"f3525000-0000-4000-8000-000000000003"}',true);
select throws_ok($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,'42501','Finance access required','JWT role text cannot acquire the service privilege');
select pg_temp.settings_actor(6);
select throws_ok($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,'42501','Finance access required','a custom role with no modules cannot read cash');
select pg_temp.settings_actor(5);
select throws_ok($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,'42501','Finance access required','owner of another workspace cannot read cash');
select pg_temp.settings_actor(4);
select results_eq($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,$$values (135700::bigint,2500::bigint)$$,'accountant finance role reads the exact inputs');
select throws_ok($$select public.update_financial_settings('f3525000-0000-4000-8000-000000000010','Synthetic denied',1,null)$$,'42501',null,'accountant cannot change owner/admin settings');
select pg_temp.settings_actor(1);
select throws_ok($$select cash_balance_satang from public.org_settings where org_id='f3525000-0000-4000-8000-000000000010'$$,'42501',null,'even an owner uses the scoped reader rather than raw money columns');
select results_eq($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,$$values (135700::bigint,2500::bigint)$$,'owner reads through the finance gate');
select is((select count(*)::int from public.read_financial_settings('f3525000-0000-4000-8000-000000000030')),0,'authorized missing settings remain missing');
select throws_ok($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000020')$$,'42501','Finance access required','finance authority never crosses workspace membership');
select throws_ok($$insert into public.org_settings(org_id,cash_balance_satang,monthly_burn_satang) values('f3525000-0000-4000-8000-000000000010',2,3) on conflict(org_id) do update set cash_balance_satang=excluded.cash_balance_satang,monthly_burn_satang=excluded.monthly_burn_satang$$,'42501',null,'the former direct upsert cannot run with sensitive SELECT revoked');
select throws_ok($$update public.org_settings set cash_balance_satang=1 where org_id='f3525000-0000-4000-8000-000000000010'$$,'42501',null,'literal cash PATCH is denied even for an owner');
select throws_ok($$update public.org_settings set monthly_burn_satang=1 where org_id='f3525000-0000-4000-8000-000000000010'$$,'42501',null,'literal burn PATCH cannot bypass the writer');
select throws_ok($$insert into public.org_settings(org_id,cash_balance_satang) values('f3525000-0000-4000-8000-000000000030',1)$$,'42501',null,'literal money INSERT cannot bypass the writer');
select lives_ok($$insert into public.org_settings(org_id,allow_negative_stock) values('f3525000-0000-4000-8000-000000000010',false) on conflict(org_id) do update set allow_negative_stock=excluded.allow_negative_stock$$,'owner retains safe shared metadata upsert');
select throws_ok($$insert into public.org_settings(org_id,data_access_log_scope) values('f3525000-0000-4000-8000-000000000030','off')$$,'42501',null,'even an owner cannot directly INSERT an unaudited logging scope');
select throws_ok($$update public.org_settings set data_access_log_scope='off' where org_id='f3525000-0000-4000-8000-000000000010'$$,'42501',null,'even an owner cannot directly PATCH the logging scope');
select lives_ok($$select public.set_data_access_log_scope('f3525000-0000-4000-8000-000000000010','all')$$,'the existing audited scope command remains authorized');
select is((select data_access_log_scope from public.org_settings where org_id='f3525000-0000-4000-8000-000000000010'),'all','the metadata read reports the command result rather than a default');
select lives_ok($$select public.update_financial_settings('f3525000-0000-4000-8000-000000000010','Synthetic renamed owner',9000,null)$$,'owner updates settings and name through the atomic writer');
select results_eq($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,$$values (9000::bigint,null::bigint)$$,'null burn clears the override without converting it to zero');
select is((select name from public.organizations where id='f3525000-0000-4000-8000-000000000010'),'Synthetic renamed owner','writer preserves workspace rename');
select throws_ok($$select public.update_financial_settings('f3525000-0000-4000-8000-000000000010','Synthetic invalid',-1,0)$$,'22023','Invalid financial settings','negative cash is rejected at the database boundary');
select throws_ok($$select public.update_financial_settings('f3525000-0000-4000-8000-000000000010','Synthetic invalid',9007199254740992,0)$$,'22023','Invalid financial settings','cash outside the safe satang range is rejected');
select throws_ok($$select public.update_financial_settings('f3525000-0000-4000-8000-000000000010','Synthetic invalid',1,-1)$$,'22023','Invalid financial settings','negative burn is rejected');
select pg_temp.settings_actor(7);
select lives_ok($$select public.update_financial_settings('f3525000-0000-4000-8000-000000000010','Synthetic renamed admin',9100,250)$$,'admin retains the authorized writer');
select lives_ok($$select public.assistant_finance_snapshot('f3525000-0000-4000-8000-000000000010')$$,'assistant finance statement still reads all its evidence');
select is(public.assistant_finance_snapshot('f3525000-0000-4000-8000-000000000010')->>'cash_balance_satang','9100','assistant snapshot uses the gated cash input');
reset role;

-- Exercise a staff identity whose current module grants were narrowed independently.
delete from public.user_roles where org_id='f3525000-0000-4000-8000-000000000010' and user_id='f3525000-0000-4000-8000-000000000007';
insert into public.user_roles(org_id,user_id,role_key) values
 ('f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000007','custom_f35250000000');
set local role authenticated;
select ok(private.is_org_staff('f3525000-0000-4000-8000-000000000010'),'fixture retains its actual admin base role');
select throws_ok($$update public.org_settings set cash_balance_satang=99 where org_id='f3525000-0000-4000-8000-000000000010'$$,'42501',null,'admin without finance cannot PATCH literal cash');
select throws_ok($$select public.update_financial_settings('f3525000-0000-4000-8000-000000000010','Synthetic denied',99,null)$$,'42501',null,'admin base role alone cannot use the finance writer');
select throws_ok($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,'42501','Finance access required','admin base role alone cannot use the finance reader');
select lives_ok($$update public.org_settings set allow_negative_stock=false where org_id='f3525000-0000-4000-8000-000000000010'$$,'safe shared metadata updates remain available to staff');
reset role;
delete from public.user_roles where org_id='f3525000-0000-4000-8000-000000000010' and user_id='f3525000-0000-4000-8000-000000000007';
insert into public.user_roles(org_id,user_id,role_key) values
 ('f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000007','admin');

-- A failed rename must roll back the preceding settings upsert in the same call.
create function pg_temp.reject_settings_rename() returns trigger language plpgsql as $$
begin
 if new.id='f3525000-0000-4000-8000-000000000010' and new.name='Synthetic rejected rename' then raise exception 'Synthetic rename failure'; end if;
 return new;
end;
$$;
create trigger synthetic_reject_settings_rename before update of name on public.organizations for each row execute function pg_temp.reject_settings_rename();
set local role authenticated;
select throws_ok($$select public.update_financial_settings('f3525000-0000-4000-8000-000000000010','Synthetic rejected rename',9999,999)$$,'P0001','Synthetic rename failure','rename failure rejects the entire update');
select results_eq($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,$$values (9100::bigint,250::bigint)$$,'failed rename leaves cash and burn unchanged');
reset role;

insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at,secret) values
 ('f3525000-0000-4000-8000-000000000050','f3525000-0000-4000-8000-000000000001','totp','verified',now(),now(),'SYNTHETICSETTINGSFACTOR');
select pg_temp.settings_actor(1);
set local role authenticated;
select throws_ok($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,'42501','Finance access required','enrolled AAL1 cannot read finance settings');
select throws_ok($$select public.update_financial_settings('f3525000-0000-4000-8000-000000000010','Synthetic denied',1,null)$$,'42501',null,'enrolled AAL1 cannot update finance settings');
select pg_temp.settings_actor(1,'aal2');
select lives_ok($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,'AAL2 restores the enrolled finance reader');
reset role;
select set_config('request.jwt.claims','{}',true);
set local role service_role;
select results_eq($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,$$values (9100::bigint,250::bigint)$$,'actual service-role invocation retains the explicit trusted contract');
select is(public.assistant_finance_snapshot('f3525000-0000-4000-8000-000000000010')->>'cash_balance_satang','9100','actual service-role assistant snapshot remains supported');
select results_eq($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000020')$$,$$values (315700::bigint,4500::bigint)$$,'trusted service reader still scopes each query to its requested workspace');
reset role;
select results_eq($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,$$values (9100::bigint,250::bigint)$$,'native database administrator retains its explicit trusted read contract');
set local role anon;
select throws_ok($$select * from public.read_financial_settings('f3525000-0000-4000-8000-000000000010')$$,'42501',null,'anonymous reader cannot inherit the definer owner privilege');
reset role;

select ok(not has_column_privilege('authenticated','public.org_settings',c,p),
  'command-only settings column stays closed: '||c||' '||p)
from unnest(array['id','created_at','updated_at','lock_date','legal_name','business_address','tax_id','tax_status','vat_rate_bps','prices_include_vat','branch_label','vat_registered','wht_rate_bps','tax_invoice_template','require_different_payment_reviewer','business_type','close_chain_head','close_chain_seq']) c
cross join unnest(array['INSERT','UPDATE']) p;

-- Pending claims reflect visible unarchived submitted expense claims scoped by role (not payment_claims).
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days) values
 ('f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000003',
  extract(year from (now() at time zone 'Asia/Bangkok'))::integer,'f3525000-0000-4000-8000-000000000004',0);
insert into public.expense_claims(id,org_id,number,employee,title,status,submitted_at,decided_by,decided_at,decision_note,paid_at,archived_at) values
 ('f3525000-0000-4000-8000-000000000101','f3525000-0000-4000-8000-000000000010','EXP-SFS-1','f3525000-0000-4000-8000-000000000002','Synthetic unmanaged submitted','submitted',now(),null,null,null,null,null),
 ('f3525000-0000-4000-8000-000000000102','f3525000-0000-4000-8000-000000000010','EXP-SFS-2','f3525000-0000-4000-8000-000000000003','Synthetic managed submitted','submitted',now(),null,null,null,null,null),
 ('f3525000-0000-4000-8000-000000000103','f3525000-0000-4000-8000-000000000010','EXP-SFS-3','f3525000-0000-4000-8000-000000000004','Synthetic own submitted','submitted',now(),null,null,null,null,null),
 ('f3525000-0000-4000-8000-000000000104','f3525000-0000-4000-8000-000000000010','EXP-SFS-4','f3525000-0000-4000-8000-000000000004','Synthetic draft excluded','draft',null,null,null,null,null,null),
 ('f3525000-0000-4000-8000-000000000105','f3525000-0000-4000-8000-000000000010','EXP-SFS-5','f3525000-0000-4000-8000-000000000002','Synthetic approved excluded','approved',now(),'f3525000-0000-4000-8000-000000000001',now(),null,null,null),
 ('f3525000-0000-4000-8000-000000000106','f3525000-0000-4000-8000-000000000010','EXP-SFS-6','f3525000-0000-4000-8000-000000000002','Synthetic rejected excluded','rejected',now(),'f3525000-0000-4000-8000-000000000001',now(),'Synthetic rejected',null,null),
 ('f3525000-0000-4000-8000-000000000107','f3525000-0000-4000-8000-000000000010','EXP-SFS-7','f3525000-0000-4000-8000-000000000002','Synthetic paid excluded','paid',now(),'f3525000-0000-4000-8000-000000000001',now(),null,now(),null),
 ('f3525000-0000-4000-8000-000000000108','f3525000-0000-4000-8000-000000000010','EXP-SFS-8','f3525000-0000-4000-8000-000000000002','Synthetic archived excluded','submitted',now(),null,null,null,null,now());
insert into public.expense_lines(id,org_id,claim_id,spent_on,description,amount_satang,position) values
 ('f3525000-0000-4000-8000-000000000201','f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000101','2090-02-01','Line 1a',11000,0),
 ('f3525000-0000-4000-8000-000000000202','f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000101','2090-02-01','Line 1b',14000,1),
 ('f3525000-0000-4000-8000-000000000203','f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000102','2090-02-01','Line 2',30000,0),
 ('f3525000-0000-4000-8000-000000000204','f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000103','2090-02-01','Line 3',45000,0),
 ('f3525000-0000-4000-8000-000000000205','f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000104','2090-02-01','Draft',99999,0),
 ('f3525000-0000-4000-8000-000000000206','f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000105','2090-02-01','Approved',88888,0),
 ('f3525000-0000-4000-8000-000000000207','f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000106','2090-02-01','Rejected',77777,0),
 ('f3525000-0000-4000-8000-000000000208','f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000107','2090-02-01','Paid',66666,0),
 ('f3525000-0000-4000-8000-000000000209','f3525000-0000-4000-8000-000000000010','f3525000-0000-4000-8000-000000000108','2090-02-01','Archived',55555,0);

select pg_temp.settings_actor(7);
set local role authenticated;
select is(public.assistant_finance_snapshot('f3525000-0000-4000-8000-000000000010')->>'pending_expense_claims_count','3','admin counts all unarchived submitted expense claims');
select is(public.assistant_finance_snapshot('f3525000-0000-4000-8000-000000000010')->>'pending_expense_claims_satang','100000','admin sums all unarchived submitted expense claims');
select pg_temp.settings_actor(1,'aal2');
select is(public.assistant_finance_snapshot('f3525000-0000-4000-8000-000000000010')->>'pending_expense_claims_count','3','owner counts all unarchived submitted expense claims');
select is(public.assistant_finance_snapshot('f3525000-0000-4000-8000-000000000010')->>'pending_expense_claims_satang','100000','owner sums all unarchived submitted expense claims');
select pg_temp.settings_actor(4);
select is(public.assistant_finance_snapshot('f3525000-0000-4000-8000-000000000010')->>'pending_expense_claims_count','2','manager/accountant counts own and managed submitted claims only');
select is(public.assistant_finance_snapshot('f3525000-0000-4000-8000-000000000010')->>'pending_expense_claims_satang','75000','manager/accountant sums own and managed submitted claims only');
reset role;
select set_config('request.jwt.claims','{}',true);
set local role service_role;
select is(public.assistant_finance_snapshot('f3525000-0000-4000-8000-000000000010')->>'pending_expense_claims_count','3','service_role counts unarchived submitted expense claims');
select is(public.assistant_finance_snapshot('f3525000-0000-4000-8000-000000000010')->>'pending_expense_claims_satang','100000','service_role sums unarchived submitted expense claims');
reset role;

select * from finish(true);
rollback;
