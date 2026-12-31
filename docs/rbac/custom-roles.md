# Custom role permissions

Settings > Roles and access lets an owner or admin choose view, create, edit, approve, and delete for each module. View is required for every action. Members receive the union of all assigned roles. Removing a grant from one role does not remove the same grant from another role.

Custom roles keep the `member` base role. An action grant never bypasses ownership, tenant isolation, finance capabilities, care-team membership, or approval separation. Global account and machine settings retain their existing authorization. Signed devices and integration services retain their separate scoped identities.

Built-in roles and grants remain immutable. The migration seeds their action grants from their existing module access; the base `member` role carries workspace and self-service modules (including requisitions) without `finance` (`20261231090300_member_role_no_finance.sql`) or `purchases` and `quotes` (`20261231090400_member_role_no_purchases_quotes.sql`), while `telesale` gains `quotes:edit` on its own draft quotes. Database reads retain the existing module, session, tenant, and ownership policies. Every role needs the requested module's view grant for direct module table reads. Web pages and application APIs use the same module boundary.

Actions also apply to direct database API writes and security-definer business commands. Editing a document includes adding, changing, or removing its content lines. Creating content lines is permitted by create or edit; removing content lines is permitted by delete or edit. Removing a parent record still requires delete. Composite operations across modules require their destination module grants.

Existing custom roles become view-only until an owner or admin grants actions. The role editor loads the complete catalog and assignments in pages so saving a role does not discard grants after the database API's row limit.

The regression suites are `lib/rbac`, `lib/module-action-boundaries.test.ts`, `lib/module-action-source.test.ts`, `db/tests/custom_role_actions.sql`, and the Go permission tests in `internal/erpwire`, `internal/erpcore`, and `internal/erpplatform`. Fixtures use synthetic data.
