-- Quotes only: when no x-bbn-branch view header is set, number new quotes at the
-- creator's effective operating site if it is an active 5-digit statutory branch,
-- so public.quotes.branch_code matches the branch-bound creator's site and the creator
-- can list and open their own draft without widening member permissions. Tax and other
-- operational series in private.document_branch stay unchanged.
begin;

create or replace function private.number_quote_on_insert()
returns trigger language plpgsql security definer set search_path = '' as $$
declare
  yr integer;
  site text;
begin
  if new.number is null or btrim(new.number) = '' or new.number ~ '^DRAFT-QUO-[0-9]{4}-' then
    yr := case
      when new.number ~ '^DRAFT-QUO-[0-9]{4}-' then split_part(new.number, '-', 3)::integer
      else extract(year from coalesce(new.issue_date, (now() at time zone 'Asia/Bangkok')::date))::integer
    end;
    site := coalesce(private.viewed_branch(new.org_id), private.effective_operating_site(new.org_id));
    if site is not null and (site !~ '^[0-9]{5}$' or not exists (
      select 1 from public.org_branches b
      where b.org_id = new.org_id and b.branch_code = site and b.active
    )) then
      site := null;
    end if;
    new.number := private.allocate_branch_document_number(new.org_id, 'QUO', yr, site);
  end if;
  return new;
end;
$$;

revoke all on function private.number_quote_on_insert() from public, anon, authenticated, service_role;

commit;
