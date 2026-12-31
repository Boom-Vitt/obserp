-- The foreign-key index audit (supabase/audit/check_fk_indexes.sql) found the executive planner's owner and team
-- keys without supporting indexes, so removing a membership or a department would scan every saved plan.
create index if not exists executive_plans_owner on private.executive_plans(org_id, owner_id);
create index if not exists executive_plans_team on private.executive_plans(org_id, team);
