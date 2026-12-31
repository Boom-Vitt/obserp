# Workspace OIDC sign-in

Pro web deployments support one OIDC provider per workspace, optional just-in-time membership provisioning, and mandatory SSO for members. Owners retain password and two-step verification for recovery. The existing MFA policy still applies after OIDC authentication.

## Configure a workspace

1. Build the web application with `BBN_EDITION=pro`.
2. Use Supabase Auth v2.197.0 or newer with custom OIDC providers. The bundled version is v2.197.0.
3. As the installation operator, register an OIDC provider through the Auth admin API. Follow the [self-hosted custom provider guide](https://supabase.com/docs/guides/self-hosting/self-hosted-custom-oauth-providers).
4. Set its identifier to `custom:ws-` followed by the lowercase workspace UUID. The owner can find it in **Settings > Single sign-on**.
5. Enable the provider, PKCE, and nonce verification. Use an HTTPS issuer and authorization endpoint. The registered issuer must match the discovery document.
6. Register the Auth service's publicly reachable `/auth/v1/callback` URL with the identity provider. Allow the application's `/auth/sso/confirm` URL in the Auth redirect allowlist.
7. As the workspace owner, enable OIDC in **Settings > Single sign-on**. Give members the workspace UUID to enter on the SSO login page.
8. Optionally enable automatic membership and choose its default role. Optionally require SSO for all members except recovery owners.

Client credentials stay in Auth and never appear in ERP settings. The ERP pins the Auth registration and issuer when enabling the binding. Changing credentials in the same registration is supported. Replacing the registration or issuer is refused, including after disabling the binding, because an identical subject from a different issuer must never inherit an existing identity's access. Moving to another issuer requires an operator-led identity migration outside this feature.

## Membership and session policy

Automatic membership is off by default. When enabled, an identity authenticated by the exact workspace provider may join with the chosen default role. Restrict the provider's application assignment to the intended users before enabling this option. Provisioning does not match email addresses or trust editable user metadata.

Only roles whose base role is `member` can be provisioning defaults. Owner, admin and accountant privileges cannot be granted through JIT. Change the provisioning default before deleting a custom role that it references. Existing members retain their assigned roles. Deactivated memberships are refused rather than reactivated. New memberships, their role assignment, and the audit entry are committed together.

The callback captures the provider-specific Auth flow before PKCE consumes it, exchanges the code, and binds its immutable provider identity and subject to the resulting live Auth session. These commands are service-only. Linked identities, generic OAuth authentication methods, and a workspace cookie alone do not grant access. Ambiguous multiple identities for the same provider and account fail closed.

Mandatory SSO checks this session proof at the database workspace boundary. Existing password sessions, sessions from other providers, and sessions for another workspace cannot inherit it. Owner recovery still requires the normal MFA checks. Account-level factor setup and session management remain available. Selecting a workspace may precede MFA; that operation only clears device registration and selects the session's notification workspace. Business access and notification registration still require MFA.

Selecting the proved workspace and clearing prior notification registrations may precede MFA. Registering notifications and accessing business data still require the normal MFA checks. Server-mediated Drive uploads and purges retain the current verified session's SSO proof.

Changing a policy invalidates its SSO session proofs and in-flight confirmations. Members sign in again. Revoking the Auth session or unlinking its exact identity ends that session's workspace access. A disabled, missing, replaced or unsafe provider also fails closed while SSO is required. Disabling the binding removes the mandatory requirement and restores ordinary member login; it does not disable the operator-managed Auth provider.

Personal delegated connector and API credentials cannot replace mandatory SSO for nonowners. Enabling the requirement revokes those existing grants, and the resolver refuses replacement human grants while the policy remains required. Separately authorized machine service grants retain their existing scopes and authorization rules.

## Deployment boundaries and verification

- The desktop native OIDC callback is not supported. Its SSO controls are hidden and starts are refused. Workspace policy still applies to native database access, including existing sessions.
- Community exposes no OIDC login or configuration controls. Database policy remains enforced if a deployment changes edition while a workspace requires SSO. An owner can recover using password and MFA.
- Operators manage provider registration and credential rotation in Auth. Workspace owners manage the workspace policy.
- Synthetic route, API and SQL tests cover provider/session proof, JIT roles, deactivation, owner recovery and direct-access enforcement. Deployment-specific provider acceptance still requires operator verification.
- `scripts/test-oidc-sso.mjs` runs a built obserpd against the isolated PostgreSQL 16 stack (`.github/scripts/pg-stack.sh`). It covers the PKCE S256 OIDC start, the refused callback while no provider is configured, password-session refusal under mandatory SSO, enrolled-member TOTP step-up to AAL2 and owner recovery access. The provider flow itself (existing-member sign-in, JIT refusal/provisioning, invalid signatures) is covered by the Go `OIDC|SSO` tests and `db/tests/workspace_oidc.sql` until obserpd's native callback is wired to a provider. Dropped with no native equivalent: the GoTrue browser CORS preflight check that `/auth/v1/user` allows supabase-js's `apikey` header. No production identity provider is used.

The callback relies on Auth's [provider-specific flow state](https://github.com/supabase/auth/blob/v2.197.0/internal/models/flow_state.go). Auth owns signature verification, discovery, state, PKCE and identity linking. The authorization-code flow does not require a nonce. The ERP adds workspace membership and session authorization; it does not implement a second token verifier.
