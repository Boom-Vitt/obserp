-- A receipt's own facts, its picture and its history, so the approver decides on what the employee photographed and a
-- returned claim can be corrected and sent again under its number. expense_receipts holds the claim as it stands,
-- expense_claim_history what happened to it. Both are read through the claim's own row policies and written only here.
-- shortcut: the picture is a bytea column, so it lives, is backed up and is erased with its claim; move it to the file
-- store (internal/cas) if receipts make the database large.

create table public.expense_receipts(
  org_id uuid not null,
  claim_id uuid not null,
  vendor text check(length(btrim(vendor)) between 1 and 200),
  document_no text check(length(btrim(document_no)) between 1 and 64),
  -- One spelling for "the same seller" and "the same number", whatever the spaces and punctuation.
  vendor_key text generated always as (nullif(regexp_replace(lower(vendor),'[[:space:][:punct:]]+','','g'),'')) stored,
  document_key text generated always as (nullif(regexp_replace(lower(document_no),'[[:space:][:punct:]]+','','g'),'')) stored,
  picture_sha256 text check(picture_sha256 ~ '^[0-9a-f]{64}$'),
  picture_type text check(picture_type in ('image/png','image/jpeg','image/webp')),
  picture bytea check(octet_length(picture) between 1 and 4194304),
  updated_at timestamptz not null default now(),
  primary key(org_id,claim_id),
  foreign key(org_id,claim_id) references public.expense_claims(org_id,id) on delete cascade,
  check((picture is null)=(picture_sha256 is null) and (picture is null)=(picture_type is null))
);
create index expense_receipts_picture on public.expense_receipts(org_id,picture_sha256) where picture_sha256 is not null;
create index expense_receipts_vendor on public.expense_receipts(org_id,vendor_key) where vendor_key is not null;
create index expense_receipts_document on public.expense_receipts(org_id,document_key) where document_key is not null;

create table public.expense_claim_history(
  id bigint generated always as identity primary key,
  org_id uuid not null,
  claim_id uuid not null,
  kind text not null check(kind in ('sent','returned','changed','withdrawn','approved','paid')),
  actor_id uuid references auth.users(id) on delete set null,
  at timestamptz not null default clock_timestamp(),
  note text check(length(note)<=2000),
  -- {"total":[12000,15000],"vendor":["ก","ข"],"picture":true}: what was and what is.
  changes jsonb check(jsonb_typeof(changes)='object'),
  foreign key(org_id,claim_id) references public.expense_claims(org_id,id) on delete cascade
);
create index expense_claim_history_claim on public.expense_claim_history(org_id,claim_id,id);
create index expense_claim_history_actor on public.expense_claim_history(actor_id);

do $$ declare t text; begin
  foreach t in array array['expense_receipts','expense_claim_history'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('grant select on public.%I to authenticated',t);
    -- The claim subquery runs under the claim's own read policies, as for public.expense_lines.
    execute format('create policy %I on public.%I for select to authenticated
      using(exists(select 1 from public.expense_claims c where c.org_id=%I.org_id and c.id=%I.claim_id))',t||'_read',t,t,t);
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated
      using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()))',t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated
      using(org_id is null or org_id<>all((select private.sso_blocked_org_ids())::uuid[]))
      with check(org_id is null or org_id<>all((select private.sso_blocked_org_ids())::uuid[]))',t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using(org_id=any((select private.module_org_ids(''{expenses}''::text[]))::uuid[]))',t);
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check(org_id=any((select private.module_org_ids(''{expenses}''::text[]))::uuid[]))',t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated
      using(org_id=any((select private.module_org_ids(''{expenses}''::text[]))::uuid[])) with check(org_id=any((select private.module_org_ids(''{expenses}''::text[]))::uuid[]))',t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using(org_id=any((select private.module_org_ids(''{expenses}''::text[]))::uuid[]))',t);
    execute format('create policy module_view on public.%I as restrictive for select to authenticated using(org_id=any((select private.module_action_org_ids(''expenses''::text,''access''::text))::uuid[]))',t);
    execute format('create trigger guard_module_action before insert or update or delete on public.%I for each row execute function private.guard_module_action()',t);
    insert into public.rls_table_registry values(t);
    insert into private.guardrail_table_rules values('public',t,'module','{expenses}','{expenses}','Read through the claim; written only by definer functions');
  end loop;
end $$;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select table_name,column_name,case when column_name in ('vendor','document_no','vendor_key','document_key','picture','actor_id','note','changes')
    then 'personal' else 'internal' end,'unverified',true
from information_schema.columns where table_schema='public' and table_name in ('expense_receipts','expense_claim_history');

-- Every road a claim can take is written down, whichever command moved it. The reminder to review it is closed here and no
-- longer by transition_expense_claim: a trigger inherits the guarded command, so the approver needs expenses:approve alone
-- and not expenses:edit, which grp_cfo, acct_manager and dept_manager do not hold.
create function private.expense_claim_moved() returns trigger
language plpgsql security definer set search_path='' as $$
declare kind text;
begin
  if new.status::text in ('approved','rejected','draft') and new.status is distinct from old.status then
    update public.activities set done=true where org_id=new.org_id and record_type='expense_claim' and record_id=new.id and not done;
  end if;
  if new.status is not distinct from old.status then return null; end if;
  kind:=case new.status::text when 'submitted' then 'sent' when 'rejected' then 'returned' when 'approved' then 'approved' when 'paid' then 'paid'
    else case when old.status::text='submitted' then 'withdrawn' end end;
  -- A returned claim that is being sent again passes through draft; that is no event of its own.
  if kind is not null then
    insert into public.expense_claim_history(org_id,claim_id,kind,actor_id,note) values(new.org_id,new.id,kind,auth.uid(),new.decision_note);
  end if;
  return null;
end $$;
create trigger expense_claim_moved after update of status on public.expense_claims for each row execute function private.expense_claim_moved();

-- Sending, withdrawing and correcting one's own claim is part of filing it, so expenses:create is enough (accountant and
-- dept_requester hold no expenses:edit). Only the commands write these rows; clients hold no UPDATE grant on them.
do $$
declare body text:=pg_get_functiondef('private.guard_module_action()'::regprocedure);
  was constant text:=E'  perform private.require_module_action(target_org,module_key,action_key);\n  if tg_op=''UPDATE'' and (new.org_id is distinct from old.org_id';
begin
  if length(body)-length(replace(body,was,''))<>length(was) then raise exception 'guard_module_action changed: expected one "%"',was; end if;
  execute replace(body,was,E'  if tg_op=''UPDATE'' and tg_table_name in (''expense_claims'',''expense_lines'',''expense_receipts'') and action_key=''edit''
      and not private.has_module_action(target_org,module_key,''edit'')
      and exists(select 1 from public.expense_claims c where c.org_id=old.org_id and c.employee=auth.uid()
        and c.id::text=case tg_table_name when ''expense_claims'' then old_data->>''id'' else old_data->>''claim_id'' end)
      and row_data->>''employee'' is not distinct from old_data->>''employee'' and row_data->>''claim_id'' is not distinct from old_data->>''claim_id'' then
    action_key:=''create'';
  end if;\n'||was);
end $$;

-- A claim of someone who works at several branches and chose none belongs to the branch that employs them, instead of
-- being refused. From 20261231098960_branch_finance_insert_stamp.sql; only the site line changed.
create or replace function public.create_expense_claim(p_org_id uuid,p_title text) returns uuid
language plpgsql security definer set search_path='' as $$
declare result uuid; num text; site text; yr integer:=extract(year from (now() at time zone 'Asia/Bangkok'));
begin
  if not private.is_org_member(p_org_id) then raise exception 'Workspace membership required';end if;
  begin
    site := private.creator_site(p_org_id,true);
  exception when invalid_parameter_value then
    select b.branch_code into site from public.hr_ssf_employees e join public.org_branches b on b.org_id=e.org_id and b.branch_code=e.home_branch and b.active
      where e.org_id=p_org_id and e.member_id=auth.uid() order by e.hire_date desc nulls last limit 1;
    if site is null then raise; end if;
  end;
  loop
    num := private.allocate_branch_document_number(p_org_id,'EXP',yr,site,true);
    exit when not exists(select 1 from public.expense_claims where org_id=p_org_id and number=num);
  end loop;
  insert into public.expense_claims(org_id,number,employee,title) values(p_org_id,num,auth.uid(),btrim(p_title)) returning id into result;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'expense_claim',result,'created','Created expense claim '||num);
  return result;
end;
$$;

-- A manual reversal still needs the original amount and decision date until finance posts it.
create function private.expense_posted(p_org uuid,p_claim uuid) returns boolean language sql stable set search_path='' as $$
  select exists(select from public.document_postings where org_id=p_org and doc_type='expense_claim'
    and doc_id=p_claim and reversal_entry_id is null)
$$;
revoke all on function private.expense_posted(uuid,uuid) from public,anon,authenticated,service_role;

-- The claimant fills in or corrects a one-receipt claim while it is a draft or was returned, never while it waits or
-- after a decision. No picture means: keep the one there is. The app has checked the picture and the words for patient data.
create function public.save_expense_receipt(p_org_id uuid,p_claim_id uuid,p_vendor text,p_document_no text,p_category text,
  p_spent_on date,p_amount_satang bigint,p_picture_sha256 text default null,p_picture_type text default null,p_picture text default null)
returns void language plpgsql security definer set search_path='' as $$
declare me uuid:=auth.uid(); claim public.expense_claims; line public.expense_lines; was public.expense_receipts; changed jsonb;
  seller text:=nullif(btrim(p_vendor),''); doc text:=nullif(btrim(p_document_no),'');
begin
  if not private.session_assurance_allowed() or not private.has_any_module(p_org_id,'{expenses}') then raise exception 'Expense access required'; end if;
  -- "The same picture" is told by this digest, so it is the picture's own.
  if p_picture_sha256 is distinct from encode(sha256(decode(p_picture,'base64')),'hex') then raise exception 'Receipt picture does not match its digest'; end if;
  select * into claim from public.expense_claims where org_id=p_org_id and id=p_claim_id and employee=me for no key update;
  if not found then raise exception 'Expense claim unavailable'; end if;
  if claim.status::text not in ('draft','rejected') then raise exception 'Expense claim is not open for changes'; end if;
  if private.expense_posted(p_org_id,p_claim_id) then raise exception 'Reverse the previous posting before changing this claim'; end if;
  if (select count(*) from public.expense_lines where org_id=p_org_id and claim_id=p_claim_id)<>1 then raise exception 'Expense claim has no single receipt'; end if;
  select * into line from public.expense_lines where org_id=p_org_id and claim_id=p_claim_id;
  select * into was from public.expense_receipts where org_id=p_org_id and claim_id=p_claim_id;
  changed:=jsonb_strip_nulls(jsonb_build_object(
    'vendor',case when was.vendor is distinct from seller then jsonb_build_array(was.vendor,seller) end,
    'document_no',case when was.document_no is distinct from doc then jsonb_build_array(was.document_no,doc) end,
    'category',case when claim.title<>btrim(p_category) then jsonb_build_array(claim.title,btrim(p_category)) end,
    'spent_on',case when line.spent_on<>p_spent_on then jsonb_build_array(line.spent_on,p_spent_on) end,
    'total',case when line.amount_satang<>p_amount_satang then jsonb_build_array(line.amount_satang,p_amount_satang) end,
    'picture',case when p_picture_sha256 is not null and was.picture_sha256 is distinct from p_picture_sha256 then true end));
  -- The employee edits the title. The accounting category belongs to the original line.
  update public.expense_claims set title=btrim(p_category) where org_id=p_org_id and id=p_claim_id and title<>btrim(p_category);
  update public.expense_lines set spent_on=p_spent_on,description=coalesce(doc,btrim(p_category)),amount_satang=p_amount_satang
    where org_id=p_org_id and id=line.id;
  insert into public.expense_receipts(org_id,claim_id,vendor,document_no,picture_sha256,picture_type,picture)
    values(p_org_id,p_claim_id,seller,doc,p_picture_sha256,p_picture_type,decode(p_picture,'base64'))
    on conflict(org_id,claim_id) do update set vendor=excluded.vendor,document_no=excluded.document_no,updated_at=now(),
      picture_sha256=coalesce(excluded.picture_sha256,expense_receipts.picture_sha256),
      picture_type=case when excluded.picture is null then expense_receipts.picture_type else excluded.picture_type end,
      picture=coalesce(excluded.picture,expense_receipts.picture);
  -- Before the first sending there is nobody to tell what changed. A claim returned before this version has no history yet.
  if changed<>'{}' and (claim.status::text='rejected' or exists(select 1 from public.expense_claim_history where org_id=p_org_id and claim_id=p_claim_id)) then
    insert into public.expense_claim_history(org_id,claim_id,kind,actor_id,changes) values(p_org_id,p_claim_id,'changed',me,changed);
  end if;
end $$;

-- The picture, only for those who may open the claim: it runs as the caller, under the row policies above.
create function public.expense_picture(p_org_id uuid,p_claim_id uuid) returns jsonb
language sql stable security invoker set search_path='' as $$
  select jsonb_build_object('type',picture_type,'sha256',picture_sha256,'data',encode(picture,'base64'))
  from public.expense_receipts where org_id=p_org_id and claim_id=p_claim_id and picture is not null
$$;

-- Other claims of this organisation for what looks like the same receipt: the same picture; or the same seller with the
-- same date and total; or the same document number with the same seller or total. Somebody's unsent draft is nobody's business.
-- A claim archived after it was sent still counts: whoever holds expenses:delete can archive their own paid one.
create function private.expense_twins(p_org uuid,p_claim uuid,p_claimant uuid,p_vendor text,p_document_no text,p_spent_on date,p_total bigint,p_sha256 text)
returns table(number text,employee uuid,same_picture boolean) language sql stable security definer set search_path='' as $$
  with k as (select nullif(regexp_replace(lower(p_vendor),'[[:space:][:punct:]]+','','g'),'') as vendor,
      nullif(regexp_replace(lower(p_document_no),'[[:space:][:punct:]]+','','g'),'') as document),
    near as (select r.* from public.expense_receipts r,k where r.org_id=p_org and r.claim_id is distinct from p_claim
      and (r.picture_sha256=p_sha256 or r.vendor_key=k.vendor or r.document_key=k.document))
  select c.number,c.employee,coalesce(r.picture_sha256=p_sha256,false)
  from near r cross join k join public.expense_claims c on c.org_id=r.org_id and c.id=r.claim_id
    cross join lateral (select min(l.spent_on) as spent_on,sum(l.amount_satang) as total from public.expense_lines l where l.org_id=c.org_id and l.claim_id=c.id) l
  where (c.status::text<>'draft' or c.employee=p_claimant) and (c.archived_at is null or c.status::text in ('submitted','approved','paid'))
    and (coalesce(r.picture_sha256=p_sha256,false)
      or coalesce(r.vendor_key=k.vendor and l.spent_on=p_spent_on and l.total=p_total,false)
      or coalesce(r.document_key=k.document and (r.vendor_key=k.vendor or l.total=p_total),false))
  order by c.created_at desc,c.number limit 20
$$;

-- Before …521, reopening a rejected claim cleared its decision fields and left only the audit entry.
-- Keep those older records conservatively and reserve new rejection entries for the decision command.
create policy expense_rejection_audit_trusted on public.audit_log as restrictive for insert to authenticated
  with check(entity<>'expense_claim' or action<>'rejected');

create function private.expense_undecided(p_org uuid,p_claim uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.expense_claims where org_id=p_org and id=p_claim and status='draft')
    and not exists(select 1 from public.expense_claim_history where org_id=p_org and claim_id=p_claim and kind in ('returned','approved','paid'))
    and not exists(select 1 from public.audit_log where org_id=p_org and entity='expense_claim' and entity_id=p_claim and action='rejected')
$$;

-- Has this receipt been claimed before? Before a claim exists the caller describes the receipt; afterwards the claim speaks
-- for itself. The claimant learns that it was, and the numbers of their own claims only; whoever decides sees every number.
create function public.expense_seen_before(p_org_id uuid,p_claim_id uuid,p_vendor text default null,p_document_no text default null,
  p_spent_on date default null,p_total_satang bigint default null,p_picture_sha256 text default null) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare me uuid:=auth.uid(); claim public.expense_claims; r public.expense_receipts; day date:=p_spent_on; total bigint:=p_total_satang; every boolean:=false;
begin
  if not private.session_assurance_allowed() or not private.has_any_module(p_org_id,'{expenses}') then raise insufficient_privilege; end if;
  if p_claim_id is null then r.vendor:=p_vendor; r.document_no:=p_document_no; r.picture_sha256:=p_picture_sha256;
  else
    select * into claim from public.expense_claims where org_id=p_org_id and id=p_claim_id;
    every:=claim.employee<>me and (private.is_org_staff(p_org_id) or (claim.status::text<>'draft' and private.expense_manages(p_org_id,claim.employee,claim.submitted_at)));
    if claim.id is null or (claim.employee<>me and not every) then raise insufficient_privilege; end if;
    select * into r from public.expense_receipts where org_id=p_org_id and claim_id=p_claim_id;
    select min(spent_on),sum(amount_satang) into day,total from public.expense_lines where org_id=p_org_id and claim_id=p_claim_id;
  end if;
  return (select jsonb_build_object('seen',count(*)>0,'same_picture',coalesce(bool_or(t.same_picture),false),
      'numbers',coalesce(jsonb_agg(t.number) filter(where every or t.employee=me),'[]'))
    from private.expense_twins(p_org_id,p_claim_id,coalesce(claim.employee,me),r.vendor,r.document_no,day,total,r.picture_sha256) t)
    ||case when claim.employee=me and claim.status='draft' and r.picture_type is not null
      then jsonb_build_object('can_remove_picture',private.expense_undecided(p_org_id,p_claim_id)) else '{}'::jsonb end;
end $$;

-- The alerts of a claim say what happened to it; the reason stays inside the app. Leave, overtime and benefits read as before.
create or replace function private.notify_hr_request() returns trigger language plpgsql security definer set search_path='' as $$
declare employee uuid; yr integer; manager uuid; submitted boolean; link text; expense boolean:=tg_table_name='expense_claims';
begin
  if expense then
    employee:=new.employee;
    yr:=extract(year from coalesce(new.submitted_at,now()) at time zone 'Asia/Bangkok');
    submitted:=new.status::text='submitted';
    link:='/expenses/'||new.id;
  else
    employee:=new.employee_id; yr:=new.year; submitted:=new.status='pending';
    link:=case when tg_table_name='hr_leave_requests' then '/hr' else '/hr/requests' end||'?year='||yr;
  end if;
  if tg_op='UPDATE' and new.status is not distinct from old.status then return null; end if;
  if submitted then
    select manager_id into manager from public.hr_leave_allowances where org_id=new.org_id and employee_id=employee and year=yr;
    if manager is not null then
      perform private.notify(new.org_id,manager,auth.uid(),'hr_approval_requested',case when expense then 'An expense needs your decision. / มีใบเบิกรอคุณอนุมัติ'
        else 'An HR request needs your review. / มีคำขอฝ่ายบุคคลรอคุณพิจารณา' end,link);
    end if;
  elsif tg_op='UPDATE' then
    perform private.notify(new.org_id,employee,auth.uid(),'hr_request_changed',case when not expense then 'Your HR request changed status. / คำขอฝ่ายบุคคลของคุณเปลี่ยนสถานะ'
      else case new.status::text when 'rejected' then 'A receipt came back to you to fix. / ใบเสร็จถูกส่งกลับให้คุณแก้ไข' when 'approved' then 'Your expense was approved. / ใบเบิกของคุณอนุมัติแล้ว'
        when 'paid' then 'Your expense was paid. / จ่ายเงินตามใบเบิกของคุณแล้ว' else 'Your expense changed. / ใบเบิกของคุณมีการเปลี่ยนแปลง' end end,link);
  end if;
  return null;
end;
$$;

revoke all on function private.expense_claim_moved(),private.expense_twins(uuid,uuid,uuid,text,text,date,bigint,text),private.expense_undecided(uuid,uuid),
  public.save_expense_receipt(uuid,uuid,text,text,text,date,bigint,text,text,text),public.expense_picture(uuid,uuid),
  public.expense_seen_before(uuid,uuid,text,text,date,bigint,text) from public,anon,authenticated,service_role;
grant execute on function public.save_expense_receipt(uuid,uuid,text,text,text,date,bigint,text,text,text),public.expense_picture(uuid,uuid),
  public.expense_seen_before(uuid,uuid,text,text,date,bigint,text) to authenticated;
notify pgrst,'reload schema';
