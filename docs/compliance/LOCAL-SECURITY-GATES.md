# Local pull request security gates

> These checks run beside or instead of GitHub CodeQL and Dependency Review. Both are free for a public repository but must be turned on in its settings. A green check is not a CodeQL result, a complete SAST audit, or proof that dependencies have no vulnerabilities. obserp is not certified by this document.

## Why these jobs exist

CodeQL upload and `actions/dependency-review-action` fail while GitHub code scanning and dependency review are not enabled in the repository settings. Turning that failure into a passing check, or dismissing code-scanning alerts, would hide the gap. The workflows in [codeql.yml](../../.github/workflows/codeql.yml) and [dependency-review.yml](../../.github/workflows/dependency-review.yml) run local checks instead. The workflow names are unchanged so existing required check names still receive a result.

## Source and workflow rules

`node .github/scripts/source-scan.mjs` reads the checked-out tree. It does not send source, workflow files, or ERP data to an external scanner.

| Language job | What it checks | What it does not check |
| --- | --- | --- |
| `javascript-typescript` | `eval` and `new Function` | Shell commands, injection through other APIs, authorization, XSS, or dependency reachability |
| `go` | `sh` or `bash` `-c` when the command argument is not a quoted string | Build tags, `go vet`, call-graph data flow, or cgo |
| `actions` | `pull_request_target` combined with a pull request head checkout, `permissions: write-all`, actions pinned to `main` / `master` / `HEAD` / `trunk`, and `uses:` values with no ref | Actions pinned to a mutable version tag such as `@v5`, multiline `uses:` values, or the behavior of a reusable workflow |

Two exceptions are written into the scanner. The trusted-runner routing expression compares the event name and the pull request head repository with this repository; that comparison is not counted as a `pull_request_target` trigger or a head checkout. `.github/scripts/runner-routing.test.mjs` evaluates the repository's own runner expressions and is the one file exempt from the `new Function` rule.

A parser failure, a file larger than 5 MB, or an unsupported language fails the job. Findings are printed as rule, path, and line. The job summary states that the run is not CodeQL.

## Dependency regression

`node .github/scripts/dependency-review.mjs` compares resolved versions in every `pnpm-lock.yaml` (the root one and `ui/pnpm-lock.yaml`) and every `go.sum` (`obserp/go.sum`) between the pull request base and head. The script still parses `pubspec.lock`, but the repository has none now that the mobile clients are native shells; `mobile/ios` and `mobile/android` have no lockfile and are outside this comparison. It sends only public package names, ecosystems, and versions to the [OSV API](https://google.github.io/osv.dev/api/). It does not send source or ERP data.

A package version that is new in the head fails the job when OSV reports an advisory that did not apply to a base version of that same package and the rating is high, critical, or unknown. Medium and low advisories stay on the weekly scan in [VULNERABILITY-MANAGEMENT.md](./VULNERABILITY-MANAGEMENT.md). An advisory that is withdrawn is ignored. If the advisory record has no rating, the job looks up that advisory id. An unknown rating still fails the pull request.

The job also fails when a lockfile cannot be parsed, a comparison commit is missing, the OSV response is malformed or incomplete, or the advisory service is unavailable. Those outcomes are not clean reviews. Version ranges in `package.json` or `go.mod` are outside this comparison; installation uses the lockfiles. `package-lock.json` and `yarn.lock` are not reviewed because this repository does not use them. An unreviewed manifest of that type is a coverage gap, not a pass.

## Run the checks on your own machine

`scripts/local/security-scan.sh [git-ref]` runs the source scan for all three languages, the pinned gitleaks history scan with `.gitleaks.toml`, `pnpm audit --prod`, and `govulncheck` in `obserp/`. That `pnpm audit` reads the root lockfile only, not `ui/pnpm-lock.yaml`. The script scans an export of the ref, not the working tree, because untracked folders such as `.scratch` make `source-scan.mjs` abort. Set `SKIP_AUDITS=1` to skip the dependency audits.

Use the pinned gitleaks the script installs (the version in `.github/scripts/install-gitleaks.sh`). A newer gitleaks reports more old test fixtures that the pinned one does not, so a Homebrew gitleaks can show findings that CI does not. These local gates are still narrower than CodeQL; see the tables above.

## Validation

[source-scan.test.mjs](../../.github/scripts/source-scan.test.mjs) and [dependency-review.test.mjs](../../.github/scripts/dependency-review.test.mjs) cover positive findings, a clean current tree, an advisory that already applied to the previous version, withdrawn and medium advisories, a malformed response, and an unavailable service. The [PR CI workflow](../../.github/workflows/pr-ci.yml) runs those tests. Passing tests establish the tested behavior. They do not establish that a later workflow run succeeded or that the product is free of vulnerabilities.
