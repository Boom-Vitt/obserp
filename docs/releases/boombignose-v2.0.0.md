# obserp 2.0.0 Release Notes (Sovereign Kernel)

- **Desktop**: `2.0.0` (macOS arm64, Developer ID signed and Apple notarized)
- **Mobile companion**: `1.0.15+17` (plus expanded SyncMesh zstd+CBOR offline vault, StrongBox/SQLCipher, and adaptive tablet views)
- **Platform delivery note**: This release ships the signed and notarized macOS arm64 disk image (`obserp-macos-arm64.dmg`) with the slim native `obserpd` kernel (`<= 365 MiB` unbundled runtime, `-1,044 MB` vs legacy Next.js/Node/PostgREST/GoTrue bundles). Windows and Linux installers remain unbuilt here while hosted runners are disabled (`OBSERP_HOSTED_RUNNERS=off`) and Windows Authenticode signing is unprovisioned.

## Sovereign Kernel Architecture Highlights

- **Single Native Go Daemon (`obserpd`)**: Replaces Next.js/Node/PostgREST/GoTrue at runtime with PQ-TLS 1.3 (`X25519MLKEM768`), XChaCha20-Poly1305 `HttpOnly; SameSite=Strict` `CookieVault`, per-request CSP nonces, DNS-rebinding & Fetch-Metadata CSRF guards, multiplexed `/ws` `pg_notify` push, and zero-fork 3-OS kernel network sensors.
- **Embedded Cream Ledger Vite SPA**: React 19 + TanStack Router/Query + 50k-row virtualized ledger (`131.11 KB` gzip initial JS), bilingual Thai/English instant switching, Sign-In / TOTP MFA / Sign-Out UI, lazy PDF & 3D chunks, and PostgreSQL integer-satang arithmetic.
- **Native Go Auth Continuity (`nativeauth`)**: Preserves compatibility with existing `auth.*` schemas (bcrypt/argon2/scrypt, TOTP replay protection, WebAuthn RP-ID/Origin checks, PKCE/nonce OIDC, and GoTrue enum columns) with zero forced account resets on upgrade.
- **OS AI Jail, CaMeL Guardrails & Page-AEAD SQLite**: Seatbelt/Landlock/JobObject sandboxing, canonical byte-0 prefix-cached `SlotRouter`, CaMeL/ASI04 taint gating, `wazero` 64 MiB zero-WASI skill sandbox, 4 KB Page-AEAD SQLite+WAL harness store, and ISO 27001:2022 Annex A v2 evidence (`docs/compliance/SOA-KERNEL-V2.md`).
