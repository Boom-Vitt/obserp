-- Item 184 (G3): every staff login files its own leave and sees its own payslips through self-service. Owner and admin
-- may give a member any one role with no base member role (set_member_roles keeps exactly the roles it is given), so
-- 20261231098820's member grant missed a login that holds only hr, sales, acct_manager and the like, and
-- /api/v2/erp/ess/me answered 403. Each built-in role below now holds the same own-leave keys as member; leave:approve
-- still decides only for the manager HR assigned (private.hr_request_decision_allowed).
-- Only roles that held an auditor-incompatible grant on main are listed, so check_auditor_grant cannot fail on an
-- existing assignment and no role that may be combined with internal_audit today loses that option. Left out on
-- purpose: internal_audit (own leave through auditor_self_service), crm_manager, contact_center, dpo, fleet_helpdesk,
-- quality_dms, knowledge_author, knowledge_approver, kb_auditor and technology_ops (no grant at all); held alone, those
-- still need the member role for leave.
begin;
alter table public.role_permissions disable trigger guard_role_permissions;
insert into public.role_permissions (role_key, permission_key)
select r.role_key, k.permission_key
from (values ('hr'), ('sales'), ('telesale'), ('warehouse'), ('clinic_staff'), ('practitioner'),
  ('acct_manager'), ('ap_accountant'), ('ar_claims_acct'), ('tax_accountant'), ('df_specialist'), ('treasury_asset'),
  ('grp_cfo'), ('grp_exec'), ('site_exec'), ('procurement_mgr'), ('buyer'), ('drug_store'), ('production_planner'),
  ('cmms_engineer'), ('pos_clinic_desk'), ('payroll_specialist'), ('credentialing'), ('dept_manager'),
  ('project_manager'), ('longstay_crm'), ('marketing')) r(role_key)
cross join (values ('leave:access'), ('leave:create'), ('leave:approve')) k(permission_key)
on conflict do nothing;
alter table public.role_permissions enable trigger guard_role_permissions;
commit;
