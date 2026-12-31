\set ON_ERROR_STOP on
\ir rls.sql
\ir guardrails.sql

select schema_name, relation_name, gap
from (select * from schema_audit_rls_gaps union all select * from schema_audit_guardrail_gaps) gaps
order by schema_name, relation_name, gap;

do $$
begin
  if exists (select 1 from schema_audit_rls_gaps union all select 1 from schema_audit_guardrail_gaps) then
    raise exception 'Exposed relations lack row level security coverage; see the rows above';
  end if;
end;
$$;
