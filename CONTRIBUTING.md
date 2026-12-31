# Contributing

Issues, documentation fixes, tests, and focused pull requests are welcome.
Please discuss substantial feature or licensing-boundary changes in an issue
before implementation. Follow the [code of conduct](CODE_OF_CONDUCT.md).

## Required contributor agreement

Before submitting a contribution, read and agree to the
[Individual Contributor License Agreement](CLA.md). Check the CLA acceptance
box in the pull request template. Contributions without affirmative CLA
acceptance cannot be merged. The acceptance record covers the submitted
contribution; do not assume an older contribution was covered retroactively.

You retain copyright and grant BoomBigNose Group Co., Ltd. the right to use and
relicense your contribution under open-source and commercial terms. Confirm
you have authority to grant those rights, including any required employer
permission. Disclose third-party sources and licenses; the CLA cannot relicense
third-party work. Do not submit secrets or private/customer material.

## Scope and implementation

Read [the license boundary](docs/OPEN_CORE_BOUNDARY.md). All features here share one
license; do not add paid-only code. BoomBigNose is a separate proprietary product
and is not in this repository; do not copy it here. Preserve third-party notices listed in [NOTICE](NOTICE).

Reuse the existing TypeScript, React, Zod, Supabase/RLS, and UI conventions.
Keep tenant scope, permission checks, validation, accessibility, error handling,
and integer-satang money calculations intact. Add focused tests for new logic
or changed behavior. Keep single-org setup and ordinary team invitations working.

## Local checks

Use Node.js 22 or later and pnpm. From the repository root, run:

```sh
pnpm install --frozen-lockfile
pnpm exec tsc --noEmit
pnpm lint
pnpm test
pnpm build
```

The ERP suite needs no live database. Integration/browser tests require a separate isolated local
Supabase setup; see [the QA gates](docs/testing/erp-gates.md).

Describe the problem, implementation, tests actually run, and any remaining
limits in your pull request. Follow [TRADEMARK.md](TRADEMARK.md) for forks and
[COMMERCIAL-LICENSE.md](COMMERCIAL-LICENSE.md) and
[LICENSE-EXCEPTION.md](LICENSE-EXCEPTION.md) for license scope. Report
security problems privately as described in [SECURITY.md](.github/SECURITY.md).
Licensing questions can be directed through https://boombignose.org.
