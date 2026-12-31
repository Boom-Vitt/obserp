-- POS completion replaced the older checkout wrapper. Defer at the shared
-- posting boundary so both immediate and reviewed sales include their receipt.
alter function private.post_pos_checkout(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,text,uuid,text,text)
 rename to credit_pos_completion_base;
revoke all on function private.credit_pos_completion_base(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,text,uuid,text,text)
 from public,anon,authenticated,service_role;
create function private.post_pos_checkout(
 p_org_id uuid,p_key uuid,p_client_id uuid,p_lines jsonb,
 p_discount_satang bigint,p_expected_total_satang bigint,p_cash_satang bigint,
 p_branch_code text,p_cashier uuid,p_method text,p_reference text
) returns jsonb language plpgsql security definer set search_path='' as $$
declare result jsonb; previous text := coalesce(current_setting('bbn.defer_credit_check',true),'');
begin
 perform set_config('bbn.defer_credit_check','on',true);
 result := private.credit_pos_completion_base(p_org_id,p_key,p_client_id,p_lines,
   p_discount_satang,p_expected_total_satang,p_cash_satang,p_branch_code,p_cashier,p_method,p_reference);
 perform set_config('bbn.defer_credit_check',previous,true);
 perform private.finish_document_credit('invoice',(result->>'invoiceId')::uuid);
 return result;
end;
$$;
revoke all on function private.post_pos_checkout(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,text,uuid,text,text)
 from public,anon,authenticated,service_role;
