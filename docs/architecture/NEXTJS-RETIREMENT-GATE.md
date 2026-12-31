# Next.js Runtime Retirement & Slim Kernel Cutover Gate (`GOAL-5`)

## Combined Installer Footprint Reduction (`1.40 GB → ≤365 MB`)

| Removed Legacy Component | Saved Footprint | Replaced By Native Go Component |
| :--- | :---: | :--- |
| Portable `node` runtime (`v22.21.1`) | **~106 MB** | `obserpd` static binary + embedded `uidist` (`kernel/static_embed.go`) |
| Traced Next.js `erp/` (`server.js` + `node_modules`) | **~86 MB** | `ui/` Vite React 19 SPA (`127.87 KB` gzip) + `internal/modules/{workspace,commercial,finance,ops}` |
| PostgREST `v16.5` binary | **~231 MB** | Direct `pgx` verified tx RPC (`internal/erpcore` + `internal/modules`) |
| Supabase Auth GoTrue `v2.197.0` | **~176 MB** | `internal/nativeauth` over `auth.{users,sessions,identities,mfa_factors}` |
| Thinned Ollama Mach-O (`v0.40.18`, GOAL-0) | **~520.5 MB** | `packaging/ollama/stage.py --prune-mlx` (arm64-only Metal runner) |
| **Combined Installer Reduction** | **`~1,120 MB` (`1.40 GB → ~280–355 MB`)** | Enforced by `bundle.ValidateSlimBundle` (`≤ 365 MiB`) & `assemble-slim-bundle.*` |

## Cutover Executed in `g5-repo-prune` (`GOAL-5` / `GOAL-6`)

1. Production `obserp/cmd/obserpd` now owns `/api/auth/*`, `/api/v2/{workspace,commercial,finance,ops}/*`, `/ws`, PQ-TLS `X25519MLKEM768`, `CookieVault`, and the embedded Cream Ledger Vite SPA (`obserp/internal/kernel/uidist`).
2. Legacy Next.js scaffolding (`app/`, `components/`, `lib/`, `ee/`, `e2e/`, `tests/`, `obserp/cmd/obserpd-spa-preview/`, `next.config.ts`, `proxy.ts`, `vitest.config.mts`, and legacy root Playwright configs) has been pruned.
3. Shared script helpers (`local/stack-lib.mjs`, `moli-public-fetch.mjs`, `totp-code.ts`), installed-app QA specs (`scripts/qa/playwright/`), and `db/audit/static-security.test.mjs` were retained outside the pruned directories.

## Verification Gates Passed in `GOAL-5`

- `obserp/internal/nativeauth`: bcrypt (`$2a$/$2b$/$2y$`), Argon2id, scrypt, RFC 6238 TOTP replay window, WebAuthn COSE `ES256`/`EdDSA` + RP-ID/Origin/signCount checks, OIDC PKCE `S256`/nonce checks, and `erpcore.NewAuthenticator` JWT verification parity.
- `obserp/internal/bundle/slim.go`: fails closed (`ErrLegacyRuntimePresent`) if `node`, `erp`, `postgrest`, or `auth` appear, enforces `≤ 365 MiB` budget, and verifies cold backup/restore round-trip via `internal/backupcrypto`.
- `packaging/collect-notices.mjs slim` + `.github/scripts/release-sbom.mjs` `createSlimSbom` + `.github/scripts/slim-bundle-sbom.test.mjs`: CycloneDX 1.6 SBOM + Ed25519 `SHA256SUMS` verification with zero legacy runtimes.
