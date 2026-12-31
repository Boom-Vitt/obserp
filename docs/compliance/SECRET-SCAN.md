# Secret scanning

> obserp is **not** certified. This is the operating procedure for the CI secret scan.

[Gitleaks](https://github.com/gitleaks/gitleaks) (MIT) runs on pull requests in the `fast` job of [pr-ci.yml](../../.github/workflows/pr-ci.yml). [secret-scan.yml](../../.github/workflows/secret-scan.yml) runs it on pushes to `main`, as a weekly full-history scan, and on manual dispatch. Neither workflow uploads a findings artifact. Logs use `--redact`. Evidence reviewed against [.gitleaks.toml](../../.gitleaks.toml) on 2026-12-31.

Pull requests scan every commit reachable from the checked-out merge commit (`HEAD`), including both the proposed branch and its base. Checkout also fetches unrelated branches; findings found only on those refs belong to their own review. Pushes to `main`, scheduled scans and manual scans retain Gitleaks' default all-ref history scan. The generated fake-token detection check runs for every event.

## When the check fails

1. Treat the finding as a real credential until you have shown it is a fake.
2. Rotate the credential at its source before deleting it from git. Removing the file does not rotate it.
3. After rotation, remove the value from the tree. History still contains it; rotation is what makes that safe.
4. Add an allowlist entry only for an intentional fake (a test fixture or a published checksum), with the reason in `.gitleaks.toml` and in this file. List a finding that remains only in an old commit by its Gitleaks fingerprint in a `.gitleaksignore` file. Do not hide it with a path or regex that would also ignore later findings.

## Current allowlist

This table lists everything `.gitleaks.toml` allows. There is no `.gitleaksignore`: this repository starts from one clean commit.

| Pattern | Reason |
| --- | --- |
| `secret-explanation-N` in a quiz row | A made-up quiz explanation in `db/tests/learning_module.sql`, used to prove answers stay hidden. |
| `malformed PEM` in the push key test | A PEM header around `!!!!` in `obserp/internal/workpush/config_test.go`, used to prove a broken key is refused. |
| `GOTRUE_JWT_SECRET=" + secret` | The supervision code for the retired bundled Auth service, still in the tree at [auth.go](../../obserp/internal/bundle/auth.go), assigns a generated secret. The value is not in the source. |
| A `sha` assignment of 64 hex digits | SHA-256 of a public release archive or license file, not a credential. |

GitHub secret scanning and push protection are repository settings. Only an owner can turn those on. This workflow does not replace that setting.
