-- Financial statement downloads (spreadsheet and printable page) use the same checksum
-- command as the other support downloads. The statements add up draft journal lines.
-- This is not signed statutory books and not a filing.
do $$
declare def text;
begin
  select pg_get_functiondef('public.record_support_export(uuid,text,text,text,integer)'::regprocedure) into def;
  -- Anchored on the first kind, so a migration that appends a kind at the end of the list still applies in either order.
  if position('(''accountant_pack_csv'',' in def)=0 then raise exception 'record_support_export kind list changed; update this migration';end if;
  def:=replace(def,'(''accountant_pack_csv'',','(''financial_statements_csv'', ''financial_statements_print'', ''accountant_pack_csv'',');
  execute def;
end;
$$;
