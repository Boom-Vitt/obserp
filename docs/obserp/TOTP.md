# Account authentication

Updated 2026-11-17. Mandatory TOTP enrollment, passkey sign-in and second-step passkeys.

## Mandatory authenticator enrollment

Every account enrolls a verified TOTP authenticator before using a workspace. The application gates and `private.session_assurance_allowed()` enforce the same default. The database also checks a token's session identifier against the live account session when present.

| Account and session | Required action |
| --- | --- |
| No verified factor | Enroll TOTP at `/login/enroll` |
| Existing passkey, no TOTP, below AAL2 | Prove that passkey, then enroll TOTP |
| Verified TOTP, below AAL2 | Verify TOTP, a passkey, or a recovery code at `/login/mfa` |
| Verified TOTP and AAL2 | Use the workspace |
| TOTP removed after an owner reset | Enroll again, even if the token still claims AAL2 |

Enrollment remains available before workspace onboarding. Raw invitation and workspace-provisioning commands also enforce assurance when inserting a membership. Unknown assurance and Auth lookup failures fail closed.

`LOCAL_TOTP_ENROLL=1` controls the older optional enrollment screen only. It does not disable mandatory enrollment. Test installations can opt out through both `OBSERP_MFA_OPTIONAL=1` and the database administrator's private `authentication_policy.totp_required=false` setting. Workspace owners and API roles cannot change that installation policy. The desktop launcher keeps the mandatory default. CI explicitly configures its disposable fixture lane and restores mandatory mode for authentication tests.

## Passkeys and recovery codes

Settings → Authenticator registers, lists, renames and removes passkeys as phishing-resistant second factors. A passkey can replace the TOTP challenge after initial password or provider sign-in. TOTP remains enrolled. The screen preserves the final TOTP authenticator; add and verify a replacement before removing the old device. Database access still fails closed if a factor is removed directly through Auth.

Passkeys need a host name and a secure browser context. The launcher derives the relying-party ID and allowed origins from the configured installation origin. The desktop defaults to localhost for offline passkeys. Numeric loopback overrides cannot be relying parties. Use the configured private HTTPS link for cross-device passkeys. CI configures a localhost relying party and exercises a virtual authenticator.

Settings → Authenticator also creates or replaces recovery codes. Newly generated codes appear once in component memory and are not written to browser storage. Each code works once. Replacing the set invalidates all old codes. The pinned Auth server owns durable attempt accounting and lockout. The launcher enables `GOTRUE_MFA_RECOVERY_CODES_ENROLL_ENABLED` and `GOTRUE_MFA_RECOVERY_CODES_VERIFY_ENABLED`; its defaults allow five failed attempts before a fifteen-minute lockout.

After recovery, add a new TOTP authenticator before deleting the lost one. An owner can reset another member from Settings → Roles and access with an `mfa_reset` audit event. Cross-workspace accounts require operator recovery rather than granting one workspace authority over another.

## Passkey sign-in (2026-11-17)

The login screen offers **Sign in with passkey** beside the password, and passkey autofill on the email field (`autocomplete="username webauthn"`, WebAuthn Conditional UI) in browsers that support it. The password keeps working; a passkey is an additional first step.

What the pinned Auth server (v2.197.0, commit `4eee58f2`) does, read from its source and checked against the running server:

- Passkey sign-in is off unless `GOTRUE_PASSKEY_ENABLED=true`. The local stack sets it with `[auth.passkey] enabled = true` in `db/config.toml`. The desktop launcher sets it for every Auth instance that has a relying party (`webAuthnRelyingParty` in `obserp/internal/bundle/auth.go`); at a numeric address there is no relying party and it stays off. It uses the same `GOTRUE_WEBAUTHN_RP_*` settings as second-factor passkeys.
- A passkey sign-in issues a session with `aal: "aal1"` and `amr: [{ "method": "passkey" }]`. The server counts only `totp`, `mfa/phone`, `mfa/webauthn` and `mfa/recovery_code` towards `aal2`. So a passkey is a first step exactly like a password: an account with a second factor continues to `/login/mfa`, one without continues to `/login/enroll`. Mandatory TOTP enrollment still applies at the application and database boundaries. `afterSignInTarget` in `lib/auth/after-sign-in.ts` is the one path both first steps take.
- The server asks for user verification as `preferred`, not `required`. A security key without a PIN therefore proves possession only. This is one more reason a passkey sign-in does not stand in for the second step.
- Sign-in passkeys live in `auth.webauthn_credentials`. Second-step passkeys live in `auth.mfa_factors`. One credential cannot serve as both, and the server has no way to skip the second step after a passkey. Registration needs a signed-in session, at `aal2` once the account has a second factor. There is no passkey sign-up endpoint, so a passkey cannot create an account. The sign-in challenge names no account, and the server answers a removed passkey, a second-step passkey and an unknown account with the same `webauthn_verification_failed`.

Both kinds use the same relying party and the same user handle. An authenticator keeps one discoverable credential per relying party and user handle, so saving a sign-in passkey on a device that already holds a second-step passkey **replaces** the second-step credential on that device, while the server still lists the old factor. The browser test confirmed this with the unguarded server call. To prevent a lock-out at the second step, Settings, Security registers a sign-in passkey with the account's second-step credential IDs in `excludeCredentials` (`secondStepCredentialIds` in `lib/auth/passkeys.ts`); the authenticator then refuses and the screen explains why. The reverse cannot be excluded, because the server does not give the browser the credential IDs of sign-in passkeys: saving a second-step passkey on a device that holds a sign-in passkey replaces the sign-in passkey there. The password still works in that case, and both screens say so. In practice one device holds one of the two per account, and a sign-in passkey pairs with an authenticator app as the second step.

What each screen does:

- Every passkey control reads `currentPasskeyBlock()` in `lib/auth/passkeys.ts`: a numeric or non-secure address, an app's embedded web view (the desktop window, the phone app), or a browser without WebAuthn. WebAuthn in an embedded Apple web view needs an associated-domains entitlement that localhost or a tailnet host cannot have, so there the add-passkey forms (Settings and `/login/enroll`) and the second-step passkey buttons on `/login/mfa` are replaced by a note to open the page in the system browser.
- `/login`: the button is disabled with a one-line reason when the page is blocked, and hidden when the server answers `passkey_disabled`. A dismissed prompt, a prompt replaced by a newer one, and a device without a passkey all arrive as the same browser error; the screen shows a quiet line and no error. An expired or already-used challenge is asked again once with a fresh one. `webauthn_verification_failed` explains that the passkey may be a second-step passkey or was removed. Only one WebAuthn request runs at a time: pressing the button cancels the pending autofill request, and autofill starts again afterwards (at most twice per page after an unknown passkey).
- `/settings/security`: **Sign-in passkeys** lists name, created and last-used dates, and adds, renames and removes them. The saved name ends with the host name, because a passkey works only at the address where it was saved. The existing card is now titled **Second-step passkeys**. Removing a passkey here does not delete it from the device.
- `/login/enroll`: requires TOTP enrollment. Sign-in and second-step passkeys are managed afterwards in Settings.
- `/login/mfa` accepts TOTP, an enrolled second-step passkey, or a recovery code.

Desktop bundle: the Next relay (`lib/supabase/native-auth-proxy.ts`) allows `POST passkeys/{authentication,registration}/{options,verify}`, `GET passkeys` and `PATCH`/`DELETE passkeys/<id>`. For those paths it passes a fixed list of error codes (`PASSKEY_ERROR_CODES`) so the screen can tell an expired prompt from an unknown passkey; every other upstream detail stays hidden. With a private HTTPS origin, the Go gateway sends the four ceremony requests from the local browser origin to the loopback Auth instance whose relying party is `localhost`, under the same proof as second-factor challenges. Listing, renaming and removing carry no relying party and use the primary instance; both share one database.

An owner's **Reset two-step verification** removes second factors only. Sign-in passkeys stay, as the password does.

Checks: `lib/auth/passkeys.test.ts`, `lib/auth/after-sign-in.test.ts`, `lib/supabase/native-auth-proxy.test.ts`, `obserp/internal/bundle/passkeys_test.go`, the live two-instance check in `passkeys_live_test.go`, and `e2e/mfa/two-step.spec.ts` (button sign-in with a security key, autofill sign-in, expired challenge, dismissed prompt, removed passkey, second-step passkey refused as a first step, and the session's `aal`/`amr` after each step). A virtual device authenticator answers the autofill request by itself; a real browser waits for the person to pick the passkey. Physical authenticators and the installed desktop app need an owner check.

## Offline passkeys

The local desktop can enroll a passkey and complete the second step of password sign-in without internet. Auth and signature verification stay on this installation. Browser code and fonts are bundled. Registration and authentication request attestation `none`; this flow uses no remote authenticator metadata service or third-party sign-in endpoint. Choose **This device** for the platform authenticator or **Security key** for a hardware key. The credential must already be available on the chosen device. Synchronization to another device can happen later.

Settings, Security shows the last successfully verified origin for each passkey. MFA sign-in offers saved passkeys for the current RP hostname; changing only the port does not change the RP. Auth still checks the current origin and signature, and the credential must be available on the chosen device. Historical factors without verified origin metadata remain selectable and display an unknown origin. Use the address where you saved them.

A passkey for localhost does not work at the private HTTPS hostname. Keep existing HTTPS passkeys. Before disconnecting, add an authenticator app at the original HTTPS address, sign in at localhost with that code, and add a separate localhost passkey. An account with only an HTTPS passkey cannot use that credential at localhost. This change does not delete or convert credentials. The browser session at the former numeric address is separate, so sign in again after the desktop starts using localhost.

When a private HTTPS origin is configured, the launcher retains its existing Auth instance and RP settings. The pinned Auth binary supports one RP per process, so a second loopback-only instance serves local passkey challenges and verification. Both instances use the installation's existing database and signing keys. The additional private port defaults to `54325`, or `OBSERP_LOCAL_AUTH_PORT`. Startup checks for collisions, and shutdown stops both owned Auth processes. The native relay selects the local instance only for factor challenge/verify requests with a configured local browser origin and the launcher's proxy proof.

A phone needs a reachable private network and the server's trusted HTTPS certificate. Its own localhost is the phone, not the desktop. Access can work on the same LAN with trusted HTTPS, but an unreachable server cannot authenticate the phone. This does not provide an offline copy of ERP on the phone.

The mandatory MFA browser tests use virtual platform and hardware authenticators, restrict requests to the isolated ERP and Auth origins before navigation, and assert RP ID `localhost` and attestation `none`. The portable bundle tests start both real Auth instances and check their RP selection, shared session verification, and process cleanup. Physical authenticator and Wi-Fi-off checks require an owner check on the installed app.

## Google sign-in and workspace admission

The operator configures `OBSERP_GOOGLE_CLIENT_ID` and `OBSERP_GOOGLE_CLIENT_SECRET` in local launcher configuration. The application receives an enablement flag only. Register the configured origin's `/auth/local/callback` with the provider. The provider and application use PKCE; the browser never receives the client secret.

Google sign-in is offered only where Auth proves email ownership: the operator flag is on and Auth's public settings report the Google provider enabled and `mailer_autoconfirm` off (#771). Installs that confirm email automatically, which are the local stack and the desktop bundle, hide the button, and `/login/google` and the desktop callback relay refuse before contacting Auth or Google. If the settings cannot be read, Google is not offered. Hosted installs that send confirmation email keep Google sign-in.

Google identities must carry the exact boolean `email_verified=true` and match the account email. Automatic linking also requires any existing local email identity to have a matching, independently verified email. Autoconfirmed timestamps and editable user metadata do not prove ownership. Legacy local accounts with unverified identities must complete actual email confirmation before Google linking; automatic linking is refused until then. Ordinary password sign-in remains available for unlinked local accounts.

Workspace owners control **Invited users only** in Settings → Invitations. The switch controls admission to that workspace. Existing members keep access. When open, the workspace's explicit join link admits a signed-in, verified account as a member. A deactivated member cannot reactivate through the link. The installation-wide signup policy remains under the machine operator's control.

## Desktop and mobile browser authentication

Google and passkeys use the system browser on embedded clients. The desktop login, MFA and security screens provide an explicit browser button. Only requests proven by the native ingress to come from the local computer can ask the desktop helper to open it. The helper accepts a proof challenge and state, constructs a fixed authentication URL, and never accepts an arbitrary URL.

The iOS companion uses an ephemeral system authentication session on the exact paired HTTPS origin. It validates the fixed callback scheme and state before posting its verifier back to that same ERP server. Pairing credentials authorize connection status only and never enter this flow.

Both clients transfer the user's own verified account through an encrypted, expiring handoff. The database stores a code hash, proof challenge and encrypted session for two minutes. Consumption is atomic and bound to the receiver origin, live account session and verified TOTP. Revoking the account session removes pending handoffs. Normal Auth cookie writing restores the embedded session. ERP records continue to travel through the existing private connection.

## Native kernel (obserpd), 2026-12-05

obserpd reads the installation policy through `public.installation_totp_required()`, because its sign-in role cannot read `private`. When the policy applies and the account has no verified TOTP factor:
- password and SSO sign-in return 403 `mfa_required` with `setup_key`, `otpauth_uri` and the enrollment ticket, and issue no session;
- a factorless session that is already open gets 401 `enrollment_required`;
- `POST /api/auth/mfa/totp/enroll` verifies the first code, issues ten recovery codes and returns an aal2 session.

Recovery codes are shown once and stored as SHA-256 hashes in `auth.mfa_recovery_codes`, under a set linked to the factor. `POST /api/auth/mfa/recovery` burns one code. Five wrong second-step codes lock that account's second step for five minutes (429 `too_many_attempts`, `Retry-After`).

The phone's offline store is opened by the native shell's bootstrap token and is exempt. Through the shared-server proxy the phone follows the server's policy. An administrator resets a lost authenticator with `obserp-cli reset-two-step`. The kernel has no member-management reset yet.

## Recover a sole owner

On the installation computer, run:

```sh
obserp-cli reset-two-step <user-uuid>
```

The command requires an existing, running, secured cluster, its private operating-system ownership credentials, and an authenticated data-directory match. It accepts no remote database address. The private database command records the operator audit, removes every factor and recovery-code set, and revokes sessions and refresh tokens in one transaction. An audit failure rolls back recovery. Sign in again and enroll a new authenticator.

## Verification

Focused web tests cover enrollment states, Google identity validation, relay boundaries, passkey rename, origin isolation and encrypted handoff behavior. SQL tests in `db/tests/strong_authentication.sql` cover mandatory assurance, admission isolation, identity linking, one-use handoffs and operator recovery rollback. The MFA browser suite exercises TOTP, passkeys, recovery consumption, regeneration, lockout and transfer into an isolated desktop session.

The owner journey (`e2e/mfa/owner-journey.spec.ts`, `ERP_E2E_OWNER=1`, last CI step on its own reset database) chains a first-account signup, mandatory TOTP, a second-step passkey, three invited roles that each set up TOTP before joining, the sidebar `lib/user-journey.ts` derives for each role, refused owner pages and APIs, and Google sign-in on an autoconfirm install. Google is configured against a mock provider (`e2e/mfa/google-mock.ts`) whose certificate and client are created per run by `.github/scripts/auth-test-features.mjs`, and Auth reaches `accounts.google.com` only through the test's proxy. Because this stack confirms email automatically, the test checks that the button is hidden, that starting `/login/google` directly is refused, that the mock redeems no code, and that the member still signs in with a password and TOTP. The server-side `guard_google_identity` refusal of unverified links is covered by `db/tests/strong_authentication.sql`.

Real Google sign-in and physical-device authenticator behavior require the installation owner's accounts and devices. Automated checks do not establish those real-world results.
