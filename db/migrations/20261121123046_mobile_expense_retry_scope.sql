-- Mobile receipts use random immutable file objects and one metadata key per capture.
alter table public.record_attachments add column capture_key uuid;
alter table public.record_attachments add constraint record_attachments_capture_type
  check (capture_key is null or record_type='expense_claim');
create unique index record_attachments_capture_key_idx
  on public.record_attachments(org_id,record_id,uploaded_by,capture_key) where capture_key is not null;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
values('record_attachments','capture_key','internal','unverified',true);

create or replace function public.capture_expense_claim(p_org_id uuid,p_client_key uuid,p_title text,p_spent_on date,p_category public.cost_category,p_description text,p_amount_satang bigint)
returns table(claim_id uuid,claim_number text,created boolean) language plpgsql security definer set search_path='' as $$
declare result uuid; actor uuid:=auth.uid();
begin
  if not private.is_org_member(p_org_id) then raise exception 'Workspace membership required';end if;
  if not private.has_any_module(p_org_id,array['expenses']) then raise exception 'Expenses access required';end if;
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
