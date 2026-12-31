-- Extend the existing working pack without changing posted journals.
create table public.year_end_preferences (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  fiscal_end_month integer not null default 12 check (fiscal_end_month between 1 and 12),
  notes jsonb not null default '{}' check (jsonb_typeof(notes) = 'object')
);
alter table public.year_end_preferences enable row level security;
alter table public.year_end_preferences force row level security;
revoke all on public.year_end_preferences from public, anon, authenticated;
grant select on public.year_end_preferences to authenticated;
create policy tenant_read on public.year_end_preferences for select to authenticated
  using (private.is_org_finance(org_id));
insert into private.guardrail_table_rules values
  ('public','year_end_preferences','module','{finance}','{finance}','Finance-only fiscal settings and year-specific working notes; command-only writes');
create policy guardrail_session on public.year_end_preferences as restrictive for all to authenticated
  using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
create policy guardrail_module_read on public.year_end_preferences as restrictive for select to authenticated
  using (private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_insert on public.year_end_preferences as restrictive for insert to authenticated
  with check (private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_update on public.year_end_preferences as restrictive for update to authenticated
  using (private.has_any_module(org_id,'{finance}'::text[])) with check (private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_delete on public.year_end_preferences as restrictive for delete to authenticated
  using (private.has_any_module(org_id,'{finance}'::text[]));

create function public.save_year_end_preferences(p_org_id uuid, p_month integer, p_year_end date, p_notes text)
returns void language plpgsql security definer set search_path = '' as $$
declare actor text;
begin
  if not private.is_org_finance(p_org_id) or not private.has_any_module(p_org_id,'{finance}'::text[]) then raise exception 'Only finance roles can change year-end preferences.'; end if;
  if p_month is null or p_month not between 1 and 12 or p_year_end is null or not isfinite(p_year_end)
    or p_year_end <> (date_trunc('month', p_year_end) + interval '1 month - 1 day')::date
    or p_notes is null or length(p_notes) > 20000 then
    raise exception 'Invalid year-end preferences.';
  end if;
  insert into public.year_end_preferences(org_id, fiscal_end_month, notes)
    values (p_org_id, p_month, jsonb_build_object(p_year_end::text, p_notes))
    on conflict (org_id) do update set fiscal_end_month = excluded.fiscal_end_month,
      notes = public.year_end_preferences.notes || excluded.notes;
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id=auth.uid();
  insert into public.audit_log(org_id,actor_id,actor_email,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),actor,'organization',p_org_id,'year_end_preferences_saved','Saved year-end preferences.',
      jsonb_build_object('fiscalEndMonth',p_month,'yearEnd',p_year_end));
end;
$$;
revoke all on function public.save_year_end_preferences(uuid,integer,date,text) from public,anon,service_role;
grant execute on function public.save_year_end_preferences(uuid,integer,date,text) to authenticated;

alter table public.journal_entries add column closing_reversal_of uuid;
alter table public.journal_entries add constraint journal_closing_reversal_fk
  foreign key (org_id, closing_reversal_of) references public.journal_entries(org_id,id);
create unique index journal_closing_reversal_once on public.journal_entries(org_id,closing_reversal_of);
alter table public.journal_entries add constraint journal_closing_reversal_marker
  check (closing_reversal_of is null or (closing_year_end is not null and closing_reversal_of <> id));

create or replace function public.post_year_end_closing(p_org_id uuid, p_year_end date)
returns uuid language plpgsql security definer set search_path = '' as $$
declare
  current_lock date;
  entry_id uuid;
  first_id uuid;
  rec record;
  n integer := 0;
  debits bigint := 0;
  credits bigint := 0;
  actor text;
begin
  if not private.is_org_finance(p_org_id) or not private.has_any_module(p_org_id,'{finance}'::text[]) then
    raise exception 'Only owners, admins, and accountants can post a year-end closing entry';
  end if;
  if p_year_end is null or not isfinite(p_year_end)
    or p_year_end <> (date_trunc('month',p_year_end) + interval '1 month - 1 day')::date then
    raise exception 'Choose the last day of the financial year.';
  end if;
  select lock_date into current_lock from public.org_settings where org_id=p_org_id for update;
  if current_lock is null or not isfinite(current_lock) or p_year_end > current_lock then
    raise exception 'Post a journal only into a closed period.';
  end if;
  if exists (select 1 from public.journal_entries e where e.org_id=p_org_id and e.closing_year_end > p_year_end
    and e.closing_reversal_of is null and not exists
    (select 1 from public.journal_entries r where r.org_id=p_org_id and r.closing_reversal_of=e.id)) then
    raise exception 'A later year is already closed.';
  end if;
  insert into public.gl_accounts(org_id,code,name_th,name_en,kind)
    values(p_org_id,'3200','กำไร (ขาดทุน) สะสม','Retained earnings','equity') on conflict(org_id,code) do nothing;
  if not exists(select 1 from public.gl_accounts where org_id=p_org_id and code='3200' and kind='equity') then
    raise exception 'Account 3200 must be an equity account.';
  end if;
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id=auth.uid();

  for rec in
    select l.account_code,(sum(l.debit_satang)-sum(l.credit_satang))::bigint as net
    from public.journal_lines l
    join public.journal_entries e on e.org_id=l.org_id and e.id=l.entry_id
    join public.gl_accounts a on a.org_id=l.org_id and a.code=l.account_code
    where l.org_id=p_org_id and e.entry_date<=p_year_end and a.kind in ('income','expense')
    group by l.account_code having sum(l.debit_satang)<>sum(l.credit_satang) order by l.account_code
  loop
    -- Reserve a line for retained earnings in every balanced chunk.
    if n=19 then
      if debits<>credits then
        insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
          values(p_org_id,entry_id,20,'3200',greatest(credits-debits,0),greatest(debits-credits,0));
      end if;
      insert into public.audit_log(org_id,actor_id,actor_email,entity,entity_id,action,summary,meta)
        values(p_org_id,auth.uid(),actor,'journal',entry_id,'journal_draft_posted','Posted a year-end closing journal.',
          jsonb_build_object('entryId',entry_id,'entryDate',p_year_end,'kind','year_end_closing','filing',false,
            'debitSatang',greatest(debits,credits),'lineCount',n+case when debits<>credits then 1 else 0 end));
      n:=0; debits:=0; credits:=0;
    end if;
    if n=0 then
      insert into public.journal_entries(org_id,entry_date,memo,created_by,closing_year_end)
        values(p_org_id,p_year_end,'Year-end closing to retained earnings '||p_year_end::text,auth.uid(),p_year_end)
        returning id into entry_id;
      first_id:=coalesce(first_id,entry_id);
    end if;
    n:=n+1;
    insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
      values(p_org_id,entry_id,n,rec.account_code,greatest(-rec.net,0),greatest(rec.net,0));
    debits:=debits+greatest(-rec.net,0); credits:=credits+greatest(rec.net,0);
    if greatest(debits,credits)>9007199254740991 then raise exception 'Closing journal exceeds safe integer satang.'; end if;
  end loop;
  if n=0 then raise exception 'Nothing to close for this year.'; end if;
  if debits<>credits then
    n:=n+1;
    insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
      values(p_org_id,entry_id,n,'3200',greatest(credits-debits,0),greatest(debits-credits,0));
  end if;
  insert into public.audit_log(org_id,actor_id,actor_email,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),actor,'journal',entry_id,'journal_draft_posted','Posted a year-end closing journal.',
      jsonb_build_object('entryId',entry_id,'entryDate',p_year_end,'kind','year_end_closing','filing',false,
        'debitSatang',greatest(debits,credits),'lineCount',n));
  return first_id;
end;
$$;

create function public.reverse_year_end_closing(p_org_id uuid,p_year_end date)
returns integer language plpgsql security definer set search_path = '' as $$
declare
  current_lock date;
  original record;
  reversal uuid;
  reversed integer := 0;
  actor text;
begin
  if not private.is_org_finance(p_org_id) or not private.has_any_module(p_org_id,'{finance}'::text[]) then raise exception 'Only finance roles can reverse year-end closing.'; end if;
  if p_year_end is null or not isfinite(p_year_end)
    or p_year_end<>(date_trunc('month',p_year_end)+interval '1 month - 1 day')::date then
    raise exception 'Choose the last day of the financial year.';
  end if;
  select lock_date into current_lock from public.org_settings where org_id=p_org_id for update;
  if current_lock is null or p_year_end>current_lock then raise exception 'Reverse only inside a closed period.'; end if;
  if exists(select 1 from public.journal_entries e where e.org_id=p_org_id and e.closing_year_end>p_year_end
    and e.closing_reversal_of is null and not exists
    (select 1 from public.journal_entries r where r.org_id=p_org_id and r.closing_reversal_of=e.id)) then
    raise exception 'Reverse later years first.';
  end if;
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id=auth.uid();
  for original in select e.id from public.journal_entries e where e.org_id=p_org_id
    and e.closing_year_end=p_year_end and e.closing_reversal_of is null
    and not exists(select 1 from public.journal_entries r where r.org_id=p_org_id and r.closing_reversal_of=e.id)
    order by e.id
  loop
    insert into public.journal_entries(org_id,entry_date,memo,created_by,closing_year_end,closing_reversal_of)
      values(p_org_id,p_year_end,'Reversal of year-end closing '||original.id::text,auth.uid(),p_year_end,original.id)
      returning id into reversal;
    insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
      select org_id,reversal,line_no,account_code,credit_satang,debit_satang
      from public.journal_lines where org_id=p_org_id and entry_id=original.id;
    insert into public.audit_log(org_id,actor_id,actor_email,entity,entity_id,action,summary,meta)
      values(p_org_id,auth.uid(),actor,'journal',reversal,'journal_draft_posted','Reversed a year-end closing journal.',
        jsonb_build_object('entryId',reversal,'entryDate',p_year_end,'kind','year_end_reversal','reverses',original.id,'filing',false));
    reversed:=reversed+1;
  end loop;
  if reversed=0 then raise exception 'No active closing entries for this year.'; end if;
  return reversed;
end;
$$;
revoke all on function public.reverse_year_end_closing(uuid,date) from public,anon,service_role;
grant execute on function public.reverse_year_end_closing(uuid,date) to authenticated;

do $$
declare def text;
begin
  select pg_get_functiondef('public.record_support_export(uuid,text,text,text,integer)'::regprocedure) into def;
  if position('''year_end_pack_csv'',' in def)=0 then raise exception 'Missing year-end export kind'; end if;
  execute replace(def,'''year_end_pack_csv'',','''year_end_pack_print'', ''year_end_pack_csv'',');
end;
$$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('year_end_preferences','org_id','internal','metadata',false),
  ('year_end_preferences','fiscal_end_month','internal','metadata',false),
  ('year_end_preferences','notes','internal','unverified',true),
  ('journal_entries','closing_reversal_of','internal','metadata',false);
