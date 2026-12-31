# GitHub Actions pins and permissions

Reviewed against the workflow source on 2026-11-13, and for the release workflow on 2026-11-17, for #240. This is evidence for the planned information security programme. It does not establish certification or a completed control.

## Pinning policy

External action and reusable workflow references use full 40-character commit SHAs with a trailing `# vX.Y.Z` comment. Docker actions require an immutable SHA-256 digest and a version comment. Local `./` actions and reusable workflows run from the checked-out commit and need no external pin. Existing major-version references were resolved through each upstream repository's GitHub commits and tags APIs, preserving their current target commits. Comments record the corresponding release version.

[PR CI](../../.github/workflows/pr-ci.yml) runs `ruby .github/scripts/action-policy.rb` and its Python regression tests. The guard parses YAML with Ruby's standard YAML library, which is present on the configured Ubuntu runner. It scans `.yml` and `.yaml` workflows and composite `action.yml` and `action.yaml` files throughout the repository. Quoted keys and flow mappings are checked. YAML aliases and multiple documents fail closed. Run-script strings and comments are not action references. The workflow also runs actionlint for GitHub syntax validation.

The existing [Dependabot configuration](../../.github/dependabot.yml) checks `github-actions` at `/` weekly, with at most two open PRs. Dependabot can update SHA pins and their version comments. A maintainer must review the upstream diff, verify the SHA belongs to that upstream repository, and retain a full release-version comment. Passing this check proves the reference format, not that an upstream action is safe.

### Release workflow

[obserp-release.yml](../../.github/workflows/obserp-release.yml) was hardened on 2026-11-17. Its thirteen tagged references were resolved through the upstream commits and tags APIs to the same commits the other workflows already pin, and the guard no longer has exceptions. The release workflow has not run with these changes. Its next tagged release is the first live check. **#240 stays open until that run succeeds.**

## Token permissions by job

All workflows use `permissions: {}` at the top level and explicit job grants. Unlisted scopes are denied. Build jobs need `contents: read` for checkout and public release downloads. Cache restore/save and same-run artifact upload/download use the Actions runtime token, so they do not require `GITHUB_TOKEN` `actions: write`. The only `actions: write` grant is the cache-deletion job. PR bundle checks call `obserp-pr-bundles.yml` with a strict `contents: read` ceiling; release installer builds called by `obserp-release.yml` grant `contents: write` only to the six jobs that stage temporary `_stage-*` archives on the draft GitHub release (deleted before verification by `publish-installers.sh`).

The table lists effective source-declared grants. Matrix entries share their job's scopes. Scheduled QA and Pages are source-reviewed here; a PR does not execute their schedule or deploy the site.

| Workflow | Job | Scopes | Reason |
| --- | --- | --- | --- |
| `backup-drill.yml` | `drill` | contents: read | Check out source, exercise synthetic backup recovery, and upload aggregate evidence. |
| `backup-drill.yml` | `report-failure` | contents: read, issues: write | Report a failed scheduled or manual drill on the default branch. |
| `obserp.yml` | `bundle-changes` | contents: read | Check out source, run checks, or build and exchange same-run artifacts. |
| `obserp.yml` | `test` | contents: read | Check out source, run checks, or build and exchange same-run artifacts. |
| `obserp.yml` | `macos` | contents: read | Check out source, run checks, or build and exchange same-run artifacts. |
| `obserp.yml` | `native-stores` | contents: read | Check out source, run checks, or build and exchange same-run artifacts. |
| `obserp-installers.yml` | `erp` | contents: read | Check out source, run checks, or build and exchange same-run artifacts. |
| `obserp-installers.yml` | `test` | contents: read | Check out source, run checks, or build and exchange same-run artifacts. |
| `obserp-installers.yml` | `windows-bundle` | contents: write | Build the Windows slim bundle and stage `_stage-*` archives on the draft release instead of GitHub Actions artifact storage. |
| `obserp-installers.yml` | `windows` | contents: write | Fetch the staged Windows bundle from the draft release and stage the signed Windows installer and smoke proof on the draft release. |
| `obserp-installers.yml` | `macos-bundle` | contents: write | Build the macOS slim bundle on the Mac and stage `_stage-*` onto the draft release when trusted signing runs on hosted `macos-15`. |
| `obserp-installers.yml` | `macos-smoke` | contents: read | Check out source, run checks, or build and exchange same-run artifacts. |
| `obserp-installers.yml` | `macos` | contents: write | Fetch the staged macOS bundle on hosted `macos-15` and stage the notarized DMG and smoke proof on the draft release. |
| `obserp-installers.yml` | `linux-bundle` | contents: write | Build the Linux slim bundle and stage `_stage-*` archives on the draft release instead of GitHub Actions artifact storage. |
| `obserp-installers.yml` | `linux` | contents: write | Fetch the staged Linux bundle from the draft release and stage the Linux installers and smoke proof on the draft release. |
| `obserp-installers.yml` | `slim-kernel-verify` | contents: read | Verify embedded Vite SPA budget, NativeAuth continuity, slim bundle guard, and slim CycloneDX SBOM. |
| `obserp-pr-bundles.yml` | `erp` | contents: read | Build or restore the embedded SPA for pull-request bundle checks in the Mac local store. |
| `obserp-pr-bundles.yml` | `macos-bundle` | contents: read | Assemble and test the macOS slim bundle for pull requests with a strict read-only token ceiling. |
| `obserp-pr-bundles.yml` | `macos-smoke` | contents: read | Smoke-test the macOS slim bundle from the Mac local store on pull requests. |
| `obserp-pr-bundles.yml` | `slim-kernel-verify` | contents: read | Verify embedded Vite SPA budget, NativeAuth continuity, slim bundle guard, and slim CycloneDX SBOM on pull requests. |
| `obserp-release.yml` | `gate` | contents: write | Read or create the draft release, verify its tag commit and trust proof, and mark a rebuilding release as a draft. |
| `obserp-release.yml` | `reuse` | actions: read, contents: write | Find earlier tested installer runs, download their artifacts, and upload them with SBOMs and a `SHA256SUMS.sig` signed by the `release-signing` environment key. |
| `obserp-release.yml` | `source` | contents: read | Check out source, run the release script tests, and upload the source record as a same-run artifact. |
| `obserp-release.yml` | `build` | contents: write | Call release installer builds so the six cross-host staging jobs can upload temporary `_stage-*` assets to the draft release. |
| `obserp-release.yml` | `publish` | contents: write | Fetch staged release artifacts from the Mac store or draft release, upload final installers, SBOMs, and signed `SHA256SUMS.sig`, and delete temporary `_stage-*` assets. |
| `cleanup-pr-caches.yml` | `cleanup` | actions: write | Delete expired Actions caches through the API. |
| `codeql.yml` | `analyze` | contents: read | Check out source and run the local source and workflow rules. Nothing is uploaded to code scanning. |
| `dependency-review.yml` | `review` | contents: read | Check out source, run checks, or build and exchange same-run artifacts. |
| `erp-e2e.yml` | `core-flows` | contents: read | Check out source, run checks, or build and exchange same-run artifacts. |
| `erp-e2e.yml` | `oidc-flow` | contents: read | Check out source and test workspace login with isolated Auth and a mock OIDC provider. |
| `issue-os-labeler.yml` | `label` | issues: write | Read issues and add or remove issue labels. |
| `pages.yml` | `deploy` | contents: read, id-token: write, pages: write | Check out site source, publish Pages, and request its deployment OIDC token. |
| `pr-checks-summary.yml` | `areas` | pull-requests: write | Read changed files and label PRs on the metadata-only target event. |
| `pr-ci.yml` | `plan` | contents: read | Compute changed-area flags and build shared PR artifacts for downstream lanes. |
| `pr-ci.yml` | `fast` | contents: read | Check out source, run checks, or build and exchange same-run artifacts. |
| `pr-ci.yml` | `bundles` | contents: read | Call installer bundle checks with a contents-read ceiling. |
| `pr-ci.yml` | `browser` | contents: read | Call browser checks with a contents-read ceiling. |
| `pr-ci.yml` | `desktop` | contents: read | Call desktop checks with a contents-read ceiling. |
| `pr-ci.yml` | `artwork` | contents: read | Check out source, render artwork, and validate installer shell syntax. |
| `pr-ci.yml` | `summary` | contents: read | Check out source and require successful lanes or intentional skips. |
| `qa-matrix.yml` | `qa` | contents: read, issues: write | Read installers, upload sanitized candidates, and reopen regressions confirmed by closure verification. |
| `qa-matrix.yml` | `report` | contents: read, issues: write | Download sanitized failure candidates and create or update grouped QA issues. |
| `release-policy.yml` | `policy` | contents: read | Check out source, run checks, or build and exchange same-run artifacts. |
| `secret-scan.yml` | `scan` | contents: read | Check out source, run checks, or build and exchange same-run artifacts. |
| `stale.yml` | `stale` | issues: write, pull-requests: write | Label, comment on, and close inactive issues and PRs. |
| `thai-erp-bench.yml` | `mock-tests` | contents: read | Check out source, run checks, or build and exchange same-run artifacts. |
| `vulnerability-scan.yml` | `scan` | contents: read, issues: write | Read dependency metadata and create or update advisory tracking issues. |

## Verification and change review

Run the guard, `actionlint`, `python3 -m unittest discover -s .github/scripts -p 'test_*.py' -v`, and `node --test .github/scripts/*.test.mjs .github/scripts/test-metadata.mjs`. Tests include a tagged checkout rejection, composite and reusable action references, quoted and flow YAML, invalid pins, the release workflow without exceptions, explicit permissions, and table coverage for every current job. PR checks supply hosted build and ERP integration evidence. They do not prove live release publication, physical-device acceptance, or scheduled QA success.

For a workflow change, update its permissions row and explain any new write scope in review. The guard rejects inherited job permissions and broad `write-all` grants in every workflow. Maintainers still review whether each requested scope is necessary. The SoA links this inventory as partial evidence for controls 8.9 and 8.32.

References: [GitHub action pinning and minimum-token guidance](https://docs.github.com/en/actions/reference/security/secure-use), [workflow permissions](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#permissions), [Dependabot GitHub Actions support](https://docs.github.com/en/code-security/dependabot/working-with-dependabot/keeping-your-actions-up-to-date-with-dependabot), and [the Ubuntu runner software manifest](https://github.com/actions/runner-images/blob/main/images/ubuntu/Ubuntu2404-Readme.md).
