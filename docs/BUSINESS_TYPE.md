# Workspace business type

The SME, Organisation, and Personal tabs keep their existing navigation behavior.
The separate **Business type** panel below the profile tip saves a preset for the active workspace.
It is also linked from Settings. Owners and admins can change it.

Choose General, Clinic, Hospital, Retail, Services, Manufacturing, or Other.
Other uses the General controls. Preview the required controls before saving.
Clinic and Hospital request explicit health consent, field encryption, masking,
read auditing, stricter retention review, and emergency access review.
Hospital also requests research export and health-data sharing controls.
Selecting Hospital does not grant the research export. An owner approves roles
for that export separately, and the file remains personal data.
Retail requests field encryption and masking. Every type retains the baseline.
Medical retention periods require review; the preset does not invent a deletion schedule.

These are configuration requirements. The panel links to each implementation issue.
Emergency access is the Records workflow; other module enforcement is still pending.
Selecting a preset does not create patient records. An owner registers a restricted
chart only on Emergency records. This setting is not a legal classification or compliance status.
It does not establish PDPA compliance or certification. A qualified Thai lawyer
and the operator must review the deployment and its processing purposes.

Changes that remove requirements display a warning and require acknowledgment.
The database checks this too, rejects stale edits, and saves an audit event in the
same transaction. A downgrade never decrypts, deletes, or releases existing records.

Integration surface:

- `org_settings.business_type` stores the workspace choice. No row means General.
- `business_type_controls(type)` returns the required control identifiers.
- `set_business_type` is the authenticated, owner/admin-only mutation.
- Profile events use `audit_log.entity = 'business_type'` with previous/next values
  and removed controls. Direct authenticated writes cannot impersonate those events.

Tests use synthetic workspaces and no patient data.
