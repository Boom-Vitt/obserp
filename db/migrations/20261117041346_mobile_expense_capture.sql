-- Offline mobile capture: the phone picks the key once, so a retried upload returns the first claim.
alter table public.expense_claims add column client_key uuid;
create unique index expense_claims_client_key_idx on public.expense_claims(org_id,employee,client_key) where client_key is not null;

create function public.capture_expense_claim(p_org_id uuid,p_client_key uuid,p_title text,p_spent_on date,p_category public.cost_category,p_description text,p_amount_satang bigint)
returns table(claim_id uuid,claim_number text,created boolean) language plpgsql security definer set search_path='' as $$
declare result uuid; actor uuid:=auth.uid();
begin
  if not private.is_org_member(p_org_id) then raise exception 'Workspace membership required';end if;
  if p_client_key is null then raise exception 'Client key required';end if;
  -- Serialize retries of one capture so the lookup sees a concurrent first attempt.
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text||actor::text||p_client_key::text,346));
  select c.id into result from public.expense_claims c where c.org_id=p_org_id and c.employee=actor and c.client_key=p_client_key;
  if found then
    return query select c.id,c.number,false from public.expense_claims c where c.org_id=p_org_id and c.id=result;
    return;
  end if;
  result:=public.create_expense_claim(p_org_id,p_title);
  update public.expense_claims c set client_key=p_client_key where c.org_id=p_org_id and c.id=result;
  insert into public.expense_lines(org_id,claim_id,spent_on,category,description,amount_satang)
    values(p_org_id,result,p_spent_on,p_category,btrim(p_description),p_amount_satang);
  return query select c.id,c.number,true from public.expense_claims c where c.org_id=p_org_id and c.id=result;
end;
$$;
revoke all on function public.capture_expense_claim(uuid,uuid,text,date,public.cost_category,text,bigint) from public,anon;
grant execute on function public.capture_expense_claim(uuid,uuid,text,date,public.cost_category,text,bigint) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
values('expense_claims','client_key','internal','unverified',true);
