-- A receipt's facts, picture and history; correcting a returned claim; the same receipt twice (20261231100521_expense_returns.sql).
-- Synthetic people only; calls are made as the app makes them.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.u(n integer) returns uuid language sql immutable as $$ select ('b5210000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid $$;
create function pg_temp.org() returns uuid language sql immutable as $$ select pg_temp.u(900) $$;
create function pg_temp.yr() returns integer language sql stable as $$ select extract(year from now() at time zone 'Asia/Bangkok')::integer $$;
create function pg_temp.call(n integer,q text) returns jsonb language plpgsql as $$
declare r jsonb;
begin
  perform set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(n))::text,true);
  set local role authenticated;
  execute 'select to_jsonb(('||q||'))' into r;
  reset role;
  return r;
end $$;
-- 'ok', or "SQLSTATE message".
create function pg_temp.try(n integer,q text) returns text language plpgsql as $$
begin
  perform pg_temp.call(n,q);
  return 'ok';
exception when others then return sqlstate||' '||sqlerrm;
end $$;
create function pg_temp.assign(n integer,employee integer,approver integer) returns text language sql as $$
  select pg_temp.try(n,format('public.hr_set_leave_allowance(%L,%L,%s,%L,null)',pg_temp.org(),pg_temp.u(employee),pg_temp.yr(),pg_temp.u(approver))) $$;
create function pg_temp.claim(n integer,amount bigint default 12300) returns uuid language plpgsql as $$
declare id uuid:=gen_random_uuid();
begin
  return (pg_temp.call(n,format('select claim_id from public.capture_expense_claim(%L,%L,%L,current_date,%L,%L,%s)',pg_temp.org(),id,'Taxi','other','Taxi',amount))#>>'{}')::uuid;
end $$;
create function pg_temp.send(n integer,claim uuid) returns text language sql as $$
  select pg_temp.try(n,format('public.transition_expense_claim(%L,%L,%L)',pg_temp.org(),claim,'submitted')) $$;
create function pg_temp.decide(n integer,claim uuid) returns text language sql as $$
  select pg_temp.try(n,format('public.transition_expense_claim(%L,%L,%L)',pg_temp.org(),claim,'approved')) $$;

create function pg_temp.sha(n integer) returns text language sql as $$ select encode(sha256(('picture '||n)::bytea),'hex') $$;
-- Fills in or corrects a claim; picture 0 sends none.
create function pg_temp.fix(n integer,claim uuid,vendor text,doc text,category text,day date,amount bigint,picture integer default 0) returns text language sql as $$
  select pg_temp.try(n,format('public.save_expense_receipt(%L,%L,%L,%L,%L,%L,%s,%L,%L,%L)',pg_temp.org(),claim,vendor,doc,category,day,amount,
    case when picture>0 then pg_temp.sha(picture) end,case when picture>0 then 'image/png' end,case when picture>0 then encode(('picture '||picture)::bytea,'base64') end)) $$;
create function pg_temp.give_back(n integer,claim uuid,why text) returns text language sql as $$
  select pg_temp.try(n,format('public.transition_expense_claim(%L,%L,%L,%L)',pg_temp.org(),claim,'rejected',why)) $$;
create function pg_temp.reopen(n integer,claim uuid) returns text language sql as $$
  select pg_temp.try(n,format('public.transition_expense_claim(%L,%L,%L)',pg_temp.org(),claim,'draft')) $$;
create function pg_temp.seen(n integer,claim uuid) returns jsonb language sql as $$
  select pg_temp.call(n,format('public.expense_seen_before(%L,%L)',pg_temp.org(),claim)) $$;
create function pg_temp.describe(n integer,vendor text,doc text,day date,amount bigint,picture integer default null) returns jsonb language sql as $$
  select pg_temp.call(n,format('public.expense_seen_before(%L,null,%L,%L,%L,%s,%L)',pg_temp.org(),vendor,doc,day,amount,pg_temp.sha(picture))) $$;
create function pg_temp.rows(n integer,tbl text,claim uuid) returns bigint language sql as $$
  select (pg_temp.call(n,format('select count(*) from public.%I where claim_id=%L',tbl,claim))#>>'{}')::bigint $$;
create function pg_temp.num(claim uuid) returns text language sql as $$ select number from public.expense_claims where id=claim $$;

-- 1 owner, 2 admin, 4 approver, 6 and 7 staff whose approver is 4, 8 a colleague, 20 another workspace.
insert into auth.users(id,email) select pg_temp.u(n),'returns'||n||'@synthetic.invalid' from generate_series(1,20) n;
insert into public.organizations(id,name,slug) values(pg_temp.org(),'Synthetic returns','synthetic-returns'),(pg_temp.u(901),'Synthetic other','synthetic-returns-other');
insert into public.memberships(org_id,user_id,role)
  select pg_temp.org(),pg_temp.u(n),(case n when 1 then 'owner' when 2 then 'admin' else 'member' end)::public.role_enum from generate_series(1,8) n
  union all select pg_temp.u(901),pg_temp.u(20),'owner';
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days)
  select pg_temp.org(),pg_temp.u(n),pg_temp.yr(),pg_temp.u(4),5 from unnest('{6,7}'::integer[]) n;
create temporary table made(k text primary key,id uuid);
insert into made values('a',pg_temp.claim(6));
create function pg_temp.c(k text) returns uuid language sql as $$ select id from made where made.k=c.k $$;

-- ── Filling in, sending, and who may look ───────────────────────────────────
select is(pg_temp.fix(6,pg_temp.c('a'),'ร้านข้าวแกงป้าแดง','RC-1','อาหาร',current_date-1,15000,1),'ok','the claimant fills in the receipt');
select is((select title||'/'||l.amount_satang||'/'||l.description||'/'||l.spent_on from public.expense_claims c join public.expense_lines l on l.claim_id=c.id where c.id=pg_temp.c('a')),
  'อาหาร/15000/RC-1/'||(current_date-1),'the claim says the same');
select is((select count(*) from public.expense_claim_history where claim_id=pg_temp.c('a')),0::bigint,'nothing happened to it yet');
select is(pg_temp.rows(4,'expense_receipts',pg_temp.c('a')),0::bigint,'the approver does not see a draft');
select is(pg_temp.send(6,pg_temp.c('a')),'ok','sent');
select is(pg_temp.rows(4,'expense_receipts',pg_temp.c('a')),1::bigint,'the approver sees the receipt');
select is(convert_from(decode(pg_temp.call(4,format('public.expense_picture(%L,%L)',pg_temp.org(),pg_temp.c('a')))->>'data','base64'),'utf8'),'picture 1','and the picture');
select is(pg_temp.call(8,format('public.expense_picture(%L,%L)',pg_temp.org(),pg_temp.c('a'))),null,'a colleague does not');
select is(pg_temp.call(20,format('public.expense_picture(%L,%L)',pg_temp.org(),pg_temp.c('a'))),null,'nor another workspace');
select is(pg_temp.rows(8,'expense_claim_history',pg_temp.c('a')),0::bigint,'nor the history');
select matches(pg_temp.try(6,format('update public.expense_receipts set vendor=%L where claim_id=%L returning 1','x',pg_temp.c('a'))),'^42','nobody writes the table directly');

-- ── Closed while it waits, open when it comes back ──────────────────────────
select is(pg_temp.fix(6,pg_temp.c('a'),'x','x','x',current_date,1),'P0001 Expense claim is not open for changes','it cannot change while it waits');
select is(pg_temp.give_back(4,pg_temp.c('a'),'The total is wrong'),'ok','the approver returns it');
select is((select message||' '||link from public.notifications where recipient_id=pg_temp.u(6) and event='hr_request_changed' order by created_at desc limit 1),
  'A receipt came back to you to fix. / ใบเสร็จถูกส่งกลับให้คุณแก้ไข /expenses/'||pg_temp.c('a'),'the alert says so, opens it, and keeps the reason in the app');
select is(pg_temp.fix(7,pg_temp.c('a'),'x','x','x',current_date,1),'P0001 Expense claim unavailable','a colleague cannot correct it');
select is(pg_temp.fix(4,pg_temp.c('a'),'x','x','x',current_date,1),'P0001 Expense claim unavailable','nor the approver');
select is(pg_temp.fix(6,pg_temp.c('a'),'ร้านข้าวแกงป้าแดง','RC-1','อาหาร',current_date-1,51000),'ok','the claimant corrects the total');
select is(pg_temp.fix(6,pg_temp.c('a'),'ร้านข้าวแกงป้าแดง','RC-1','อาหาร',current_date-1,51000,2),'ok','then the picture');
select is(pg_temp.fix(6,pg_temp.c('a'),'ร้านข้าวแกงป้าแดง','RC-1','อาหาร',current_date-1,51000),'ok','saving the same again');
select is((select picture_sha256 from public.expense_receipts where claim_id=pg_temp.c('a')),pg_temp.sha(2),'keeps the picture');
select is(pg_temp.try(6,format('public.save_expense_receipt(%L,%L,%L,%L,%L,%L,%s,%L,%L,%L)',pg_temp.org(),pg_temp.c('a'),'ร้านข้าวแกงป้าแดง','RC-1','อาหาร',current_date-1,51000,d.sha,'image/png',d.picture)),
  'P0001 Receipt picture does not match its digest',d.what) from (values(pg_temp.sha(3),encode('picture 4','base64'),'a picture is not saved under the digest of another, which would hide that it was claimed before'),
  (pg_temp.sha(3),null,'nor a digest without its picture')) d(sha,picture,what);
select is(pg_temp.reopen(6,pg_temp.c('a'))||pg_temp.send(6,pg_temp.c('a')),'okok','and sends it again');
select is((select string_agg(kind||coalesce(' '||note,'')||coalesce(' '||changes::text,''),' | ' order by id) from public.expense_claim_history where claim_id=pg_temp.c('a')),
  'sent | returned The total is wrong | changed {"total": [15000, 51000]} | changed {"picture": true} | sent','the history says what happened, and nothing twice');
select is(pg_temp.rows(4,'expense_claim_history',pg_temp.c('a')),5::bigint,'the approver reads it');
select is((select count(*) from public.workflow_cases where subject_id=pg_temp.c('a')),2::bigint,'each sending is its own work');
select is(pg_temp.decide(4,pg_temp.c('a')),'ok','approved');
select is(pg_temp.fix(6,pg_temp.c('a'),'x','x','x',current_date,1),'P0001 Expense claim is not open for changes','and closed again');

-- A match on date and total alone is reviewed by its owner, independently of the seller/photo warning.
savepoint corrected;
insert into made values('first',pg_temp.claim(6,6500)),('back',pg_temp.claim(6,4900)),('colleague',pg_temp.claim(7,6500));
select is(pg_temp.fix(6,pg_temp.c('first'),'City cab','S-112','Taxi',current_date,6500)||
  pg_temp.fix(7,pg_temp.c('colleague'),'Another cab','S112','Taxi',current_date,6500),'okok','same total, different employees and receipts');
select is(pg_temp.send(6,pg_temp.c('first'))||pg_temp.send(7,pg_temp.c('colleague')),'okok','two employees can file unrelated receipts for the same total');
select is(pg_temp.fix(6,pg_temp.c('back'),null,null,'Taxi',current_date-1,4900)||pg_temp.send(6,pg_temp.c('back'))||
  pg_temp.give_back(4,pg_temp.c('back'),'Check date and total'),'okokok','a different receipt is returned');
select is(pg_temp.fix(6,pg_temp.c('back'),null,null,'Taxi',current_date,6500),'ok','the corrected date and total now match');
create temporary table matched as select pg_temp.seen(6,pg_temp.c('back'))->'review' as review;
select is((select review->'numbers' from matched),jsonb_build_array(pg_temp.num(pg_temp.c('first'))),'only my matching claim number is shown');
select is((select review->'matches' from matched),jsonb_build_array(jsonb_build_object('id',pg_temp.c('first'),'claim_no',pg_temp.num(pg_temp.c('first')),
  'vendor','City cab','document_no','S-112')),'the claimant can compare only their own original seller and document number');
select matches((select review->>'reviewed' from matched),'^[a-f0-9]{64}$','a returned claim can be reviewed before it is reopened');
select is(pg_temp.seen(4,pg_temp.c('back'))->'review',null,'the approver receives no claimant review');
select is(pg_temp.reopen(6,pg_temp.c('back')),'ok','reopen the corrected receipt');
select is(pg_temp.send(6,pg_temp.c('back')),'OBE01 Review the matching expense claims','legacy direct submission cannot silently repeat a receipt');
select is((select status::text from public.expense_claims where id=pg_temp.c('back')),'draft','a refused direct submission stays a draft');
create function pg_temp.reviewed_send(claim uuid,reviewed text) returns text language sql as $$
  select pg_temp.try(6,format('public.transition_expense_claim(%L,%L,''submitted'',p_reviewed=>%L)',pg_temp.org(),claim,reviewed)) $$;
select is(pg_temp.reviewed_send(pg_temp.c('back'),repeat('0',64)),'OBE01 Review the matching expense claims','a wrong confirmation cannot be used');
savepoint identical;
select is(pg_temp.fix(6,pg_temp.c('back'),E'\tCITY Cab ',E' S-112\n','Taxi',current_date,6500),'ok','the corrected receipt now repeats the first one');
select is(pg_temp.reviewed_send(pg_temp.c('back'),(select review->>'reviewed' from matched)),
  'OBE02 This receipt has already been submitted','direct submission compares seller case-insensitively and trims both fields');
select is((select status::text from public.expense_claims where id=pg_temp.c('back')),'draft','the rejected duplicate stays editable');
select is((select count(*) from public.expense_claim_history where claim_id=pg_temp.c('back') and kind='sent'),1::bigint,'no second send is recorded');
select is(pg_temp.send(6,pg_temp.c('first')),'ok','replaying the original submitted receipt remains idempotent');
rollback to identical;
insert into made values('third',pg_temp.claim(6,6500));
select is(pg_temp.reviewed_send(pg_temp.c('third'),(select review->>'reviewed' from matched)),'ok','a reviewed draft may be sent as a separate claim');
select is(pg_temp.reviewed_send(pg_temp.c('back'),(select review->>'reviewed' from matched)),'OBE01 Review the matching expense claims','a changed list needs a new review');
select is(pg_temp.reviewed_send(pg_temp.c('back'),pg_temp.seen(6,pg_temp.c('back'))#>>'{review,reviewed}'),'ok','send the corrected claim with a fresh confirmation');
select is(pg_temp.send(6,pg_temp.c('back')),'ok','a replay of a waiting claim needs no new confirmation');
select is((select count(*) from public.activities where record_id=pg_temp.c('back') and not done),1::bigint,'only one review task remains');
select is((select count(*) from public.expense_claim_history where claim_id=pg_temp.c('back') and kind='sent'),2::bigint,'only the first send and one resubmission are recorded');
rollback to corrected;

-- ── The same receipt again ──────────────────────────────────────────────────
select is(pg_temp.describe(6,'Other','',current_date,100,9),'{"seen":false,"numbers":[],"same_picture":false}','a new receipt');
select is(pg_temp.describe(6,'ร้าน ข้าวแกง ป้าแดง.',null,current_date-1,51000),jsonb_build_object('seen',true,'same_picture',false,'numbers',jsonb_build_array(pg_temp.num(pg_temp.c('a')))),
  'the same seller, date and total, however it is spaced: the claimant is told which of their claims');
select is(pg_temp.describe(7,'ร้านข้าวแกงป้าแดง','rc 1',current_date,7),'{"seen":true,"numbers":[],"same_picture":false}','somebody else''s: told that, not whose');
select is(pg_temp.describe(7,'x','x',current_date,7,2),'{"seen":true,"numbers":[],"same_picture":true}','the same picture');
select is((pg_temp.describe(7,'ร้านข้าวแกงป้าแดง',null,current_date-1,50000)->>'seen'),'false','the same seller and day with another total is another meal');
select is((pg_temp.describe(7,null,null,current_date-1,51000)->>'seen'),'false','a day and a total alone say nothing');
select matches(pg_temp.try(20,format('public.expense_seen_before(%L,null,%L)',pg_temp.org(),'ร้านข้าวแกงป้าแดง')),'^42501','another workspace cannot ask');
insert into made values('b',pg_temp.claim(7));
select is(pg_temp.fix(7,pg_temp.c('b'),'ร้านข้าวแกงป้าแดง','RC-1','อาหาร',current_date-1,51000,2),'ok','a second person claims it');
select is(pg_temp.seen(7,pg_temp.c('b')),'{"seen":true,"numbers":[],"same_picture":true,"can_remove_picture":true}','the warning still lets the claimant remove a new draft picture');
select is((pg_temp.describe(6,'ร้านข้าวแกงป้าแดง','RC-1',current_date-1,51000,2)->'numbers'),jsonb_build_array(pg_temp.num(pg_temp.c('a'))),'an unsent draft of somebody else is not counted');
select is(pg_temp.send(7,pg_temp.c('b')),'ok','a warning, not a block');
select is(pg_temp.seen(4,pg_temp.c('b')),jsonb_build_object('seen',true,'same_picture',true,'numbers',jsonb_build_array(pg_temp.num(pg_temp.c('a')))),'the approver sees the other number');
select matches(pg_temp.try(8,format('public.expense_seen_before(%L,%L)',pg_temp.org(),pg_temp.c('b'))),'^42501','a colleague cannot ask about it');
-- An admin, HR or owner may archive a claim, their own too: that hides it from the list and does not make a paid receipt new.
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days) values(pg_temp.org(),pg_temp.u(2),pg_temp.yr(),pg_temp.u(4),5);
create function pg_temp.archive(n integer,claim uuid) returns text language sql as $$
  select pg_temp.try(n,format('public.erp_archive_record(%L,%L,%L)',pg_temp.org(),'expense_claim',claim)) $$;
insert into made values('hidden',pg_temp.claim(2)),('dropped',pg_temp.claim(2));
select is(pg_temp.fix(2,pg_temp.c('hidden'),'Riverside Taxi','T-9','Taxi',current_date,90000,5)||pg_temp.send(2,pg_temp.c('hidden'))||pg_temp.decide(4,pg_temp.c('hidden'))||pg_temp.archive(2,pg_temp.c('hidden')),
  'okokokok','an admin archives their own approved claim');
select is(pg_temp.describe(2,'Riverside Taxi','T-9',current_date,90000,5),jsonb_build_object('seen',true,'same_picture',true,'numbers',jsonb_build_array(pg_temp.num(pg_temp.c('hidden')))),'its receipt is still known');
select is(pg_temp.fix(2,pg_temp.c('dropped'),'Night Cafe','N-1','Food',current_date,4000)||pg_temp.send(2,pg_temp.c('dropped'))||pg_temp.give_back(4,pg_temp.c('dropped'),'Why')||pg_temp.archive(2,pg_temp.c('dropped')),
  'okokokok','one that came back and was given up');
select is((pg_temp.describe(2,'Night Cafe','N-1',current_date,4000)->>'seen'),'false','leaves its receipt free to claim');
-- A claim that was returned before this version has no history yet.
insert into made values('before',pg_temp.claim(7));
select is(pg_temp.fix(7,pg_temp.c('before'),'Old Shop','O-1','Food',current_date,700)||pg_temp.send(7,pg_temp.c('before'))||pg_temp.give_back(4,pg_temp.c('before'),'Old reason'),'okokok','a claim came back');
delete from public.expense_claim_history where claim_id=pg_temp.c('before');
select is(pg_temp.fix(7,pg_temp.c('before'),'Old Shop','O-1','Food',current_date,900),'ok','and is corrected after the update');
select is((select string_agg(kind||' '||changes::text,' ') from public.expense_claim_history where claim_id=pg_temp.c('before')),'changed {"total": [700, 900]}','the approver still learns that the total changed');
-- An unsent draft is nobody else's business.
insert into made values('unsent',pg_temp.claim(7));
select is(pg_temp.fix(7,pg_temp.c('unsent'),'Quiet Shop','Q-1','Food',current_date,3300,9),'ok','a colleague keeps a draft');
select is(pg_temp.describe(6,'Quiet Shop','Q-1',current_date,3300,9),'{"seen": false, "numbers": [], "same_picture": false}','nobody else hears of it');
select is(pg_temp.describe(7,'Quiet Shop','Q-1',current_date,3300,9)->>'seen','true','and they are reminded of it themselves');
-- The same receipt in another workspace is never mentioned.
insert into made values('far',(pg_temp.call(20,format('select claim_id from public.capture_expense_claim(%L,%L,%L,current_date,%L,%L,%s)',pg_temp.u(901),gen_random_uuid(),'Taxi','other','Taxi',100))#>>'{}')::uuid);
select is(pg_temp.try(20,format('public.save_expense_receipt(%L,%L,%L,%L,%L,%L,%s,%L,%L,%L)',pg_temp.u(901),pg_temp.c('far'),'Far Shop','FAR-1','Taxi',current_date,100,pg_temp.sha(7),'image/png',encode('picture 7','base64'))),'ok','another workspace has a receipt');
update public.expense_claims set status='submitted',submitted_at=now() where id=pg_temp.c('far');
select is((pg_temp.describe(6,'Far Shop','FAR-1',current_date,100,7)->>'seen'),'false','which this one never hears of');

-- ── Whoever HR may choose can decide, whatever role lets them ───────────────
-- One person per role that may be chosen, with that role alone, and one with a custom role that only approves.
insert into public.roles(key,org_id,base_role,position,name_en,name_th) values('custom_b52100000001',pg_temp.org(),'member',99,'Approver','ผู้อนุมัติ');
insert into public.role_permissions(role_key,permission_key) values('custom_b52100000001','expenses:access'),('custom_b52100000001','expenses:approve');
create temporary table chosen as select role_key,(30+row_number() over(order by role_key))::integer as n
  from public.role_permissions where permission_key='expenses:approve' group by role_key;
insert into auth.users(id,email) select pg_temp.u(n),'returns'||n||'@synthetic.invalid' from chosen;
insert into public.memberships(org_id,user_id,role) select pg_temp.org(),pg_temp.u(n),'member' from chosen;
delete from public.user_roles where org_id=pg_temp.org() and user_id in (select pg_temp.u(n) from chosen);
insert into public.user_roles(org_id,user_id,role_key) select pg_temp.org(),pg_temp.u(n),role_key from chosen;
select ok((select count(*) from chosen)>=8 and (select array_agg(role_key) from chosen) @> '{grp_cfo,acct_manager,dept_manager,member,custom_b52100000001}','the roles that approve are all here');
select is((select string_agg(role_key,' ') from chosen where not private.hr_can_approve(pg_temp.org(),pg_temp.u(n))),'custom_b52100000001','one who decides expenses but not leave cannot be chosen: an approver gets both');
insert into public.role_permissions(role_key,permission_key) values('custom_b52100000001','leave:access'),('custom_b52100000001','leave:approve');
select is((select string_agg(role_key,' ') from chosen where not private.hr_can_approve(pg_temp.org(),pg_temp.u(n))),null,'HR may choose each of them');
create function pg_temp.round_trip(role text,who integer) returns text language plpgsql as $$
declare c uuid;
begin
  update public.hr_leave_allowances set manager_id=pg_temp.u(who) where org_id=pg_temp.org() and employee_id=pg_temp.u(6);
  c:=pg_temp.claim(6,12300+who);
  return pg_temp.send(6,c)||' '||pg_temp.give_back(who,c,'Why')||' '||pg_temp.reopen(6,c)||' '||pg_temp.send(6,c)||' '||pg_temp.decide(who,c)
    ||' '||(select count(*) from public.activities where record_type='expense_claim' and record_id=c and not done)||' open';
end $$;
select is(pg_temp.round_trip(role_key,n),'ok ok ok ok ok 0 open',role_key||' returns and approves') from chosen order by role_key;

-- ── Whoever may file a claim can send it ────────────────────────────────────
create temporary table filer as select role_key,(60+row_number() over(order by role_key))::integer as n
  from public.role_permissions where permission_key='expenses:create' group by role_key;
insert into auth.users(id,email) select pg_temp.u(n),'returns'||n||'@synthetic.invalid' from filer;
insert into public.memberships(org_id,user_id,role) select pg_temp.org(),pg_temp.u(n),'member' from filer;
delete from public.user_roles where org_id=pg_temp.org() and user_id in (select pg_temp.u(n) from filer);
insert into public.user_roles(org_id,user_id,role_key) select pg_temp.org(),pg_temp.u(n),role_key from filer;
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days) select pg_temp.org(),pg_temp.u(n),pg_temp.yr(),pg_temp.u(4),5 from filer;
create function pg_temp.filed(who integer) returns text language plpgsql as $$
declare c uuid:=pg_temp.claim(who);
begin
  return pg_temp.fix(who,c,'Shop '||who,null,'Taxi',current_date,200)||' '||pg_temp.send(who,c)||' '||pg_temp.give_back(4,c,'Why')||' '||
    pg_temp.fix(who,c,'Shop '||who,null,'Taxi',current_date,300)||' '||pg_temp.reopen(who,c)||' '||pg_temp.send(who,c);
end $$;
select is(pg_temp.filed(n),'ok ok ok ok ok ok',role_key||' fills in, sends, corrects and sends again') from filer order by role_key;

-- ── Several branches and none chosen ────────────────────────────────────────
insert into public.org_branches(org_id,branch_code,name,address) values(pg_temp.org(),'00000','HQ','-'),(pg_temp.org(),'00001','One','-');
insert into public.org_sites(org_id,site_code,name) values(pg_temp.org(),'00000','HQ'),(pg_temp.org(),'00001','One') on conflict do nothing;
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(7),'grp_exec');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(2))::text,true);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes,requested_by) values(pg_temp.org(),pg_temp.u(7),'grp_exec','{00000,00001}','{}',pg_temp.u(2));
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(1))::text,true);
update public.staff_role_bindings set active=true,approved_by=pg_temp.u(1) where org_id=pg_temp.org();
select is(pg_temp.try(7,format('public.create_expense_claim(%L,%L)',pg_temp.org(),'Taxi')),'22023 Choose an operating site before creating this record','without an employing branch they are told to choose one');
insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,hire_date,home_branch) values(gen_random_uuid(),pg_temp.org(),pg_temp.u(7),'E7','P07',current_date-30,'00001');
select matches(pg_temp.num(pg_temp.claim(7)),'^EXP-00001-','otherwise the claim belongs to the branch that employs them');

select is((select string_agg(p.proname,' ' order by p.proname) from pg_proc p where p.proname in ('save_expense_receipt','expense_picture','expense_seen_before','expense_twins','expense_claim_moved','expense_undecided','expense_posted')
  and (has_function_privilege('anon',p.oid,'execute') or has_function_privilege('service_role',p.oid,'execute')
    or (p.pronamespace='private'::regnamespace and has_function_privilege('authenticated',p.oid,'execute')))),null,'only the three commands are callable, and only signed in');
-- ── A new approver is sent to what waits ────────────────────────────────────
insert into made values('moved',pg_temp.claim(7));
select is(pg_temp.send(7,pg_temp.c('moved'))||pg_temp.assign(1,7,8),'okok','a claim waits, and no leave, when the approver changes');
select is((select link from public.notifications where recipient_id=pg_temp.u(8) and event='hr_approval_requested' order by created_at desc,id limit 1),'/expenses','the alert opens the claims, not the leave page');

select * from finish();
rollback;
