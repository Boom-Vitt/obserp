# Click-timing baseline

Measured 2026-11-19 on branch `perf/baseline-harness`, for the owner's goal in
`.project-memory/DECISIONS.md` (2026-11-19): every click shows a visible
response within 100 ms, and page switches finish within 300 ms at p95. This
phase only measures; nothing in the app was changed. Phase C turns the findings
below into separate fix PRs.

The Phase C fixes have merged and the targets were measured again: see [After Phase C (2026-11-19)](#after-phase-c-2026-11-19) at the end. The text from here to that
section is the Phase B record and is left as it was.

## Summary

- On the five-row seed every click meets both targets, with little room on the
  first: feedback p50 is 69 ms and p95 91 ms over 100 samples, the slowest page
  switches show feedback at 91 to 94 ms, and `/settings`, `/chat` and "save new
  client" settle at 184 to 206 ms because the page or the form starts more
  requests after it opens.
- Feedback is the server's render time plus 10 to 20 ms. Nothing is drawn
  between the click and the response, so the 100 ms target is a bet on server
  time for every page.
- Server time does not stay flat as data grows. With 225 `clients` rows
  (a very small workspace) `/clients` takes 326 ms on the server and
  `/dashboard` 628 ms, because row-level security calls helper functions once
  per row (about 1.2 ms per row). This is the largest risk to both targets.
- Every server action and route handler makes 5 to 6 sequential Auth calls
  (about 90 to 125 ms); a normal page render makes one (about 24 ms).
- Normal and quiet runs agree to within noise, and a third set taken while this
  PR's CI job ran on the same Mac (load average 7 to 20 on 18 cores) was no
  slower. The numbers are not an artifact of CI load on this machine.

## Method

### Machine and software

| | |
|---|---|
| Machine | Apple M5 Max, 18 cores (18 physical), 48 GB RAM, macOS 26.6.2 |
| App | Production build (`pnpm build`), run as `node .next/standalone/server.js`, the way the desktop app runs the ERP. Next.js 16.4.5, React 19.3.1, Node 24.20.0 |
| Data | Isolated Supabase lane stack (`erp-95ba7a2ee5-3`, Docker): all 328 migrations plus `db/seed.sql`, TOTP not required. Synthetic data only: one workspace, 5 clients |
| Browser | Playwright 1.65.0, Chromium headless shell, Desktop Chrome profile, 1280x720, no CPU or network throttling |
| User | Seeded demo owner, signed in through the real form |

### What a run does

`scripts/perf/clicks.perf.ts` signs in, then repeats 6 rounds (round 0 is a
warm-up and is discarded, rounds 1 to 5 are recorded). A round performs 20
clicks, each after hovering the target for 300 ms the way a person would:

- 14 sidebar page switches: `/clients`, `/deals`, `/quotes`, `/finance`,
  `/expenses`, `/inventory`, `/products`, `/purchases`, `/vendors`,
  `/projects`, `/reports`, `/settings`, `/chat`, `/dashboard`. Collapsed sidebar
  groups are opened first with a native toggle that is not timed.
- Filter clients "this month", open a client record, open the new-client form,
  save a new client (a server action), open Ctrl K search (the button), toggle
  the sidebar.

For each click it records:

- **Feedback**: milliseconds from `pointerdown` to the first meaningful DOM
  change. **Settled**: the last meaningful DOM change, declared once nothing
  meaningful has changed for 500 ms and no foreground request is still open.
  `scripts/perf/probe.js` decides what is meaningful: nodes added or removed,
  text edits, and state attributes (`aria-current`, `data-active`, `disabled`,
  `open` and a few others). It ignores style and class churn, hover tooltips,
  the notification badge, live regions and Next's route announcer.
- **Long tasks** (main thread blocked for 50 ms or more) inside the window.
- **Server side**, from `scripts/perf/server-timing.cjs`, an opt-in
  `--require` hook that logs, per request, the path (no query string, ids
  replaced), kind (page, RSC, prefetch, action), duration and every outgoing
  `fetch` to Auth and PostgREST with its time to response headers. Streams and
  polls (`/api/notifications/events`, `/chat/events`, `/api/desktop-window`)
  are excluded from the click's foreground time. Prefetches are counted
  separately. **Server ms** is the longest foreground request in the click's
  window. For `/settings`, `/chat` and `/dashboard` that is a follow-up request,
  not the page render.
- **SQL ms**, from `pg_stat_statements` (reset before each click) for every
  role except `supabase_auth_admin`. It includes background statements that
  land in the window (the notification poll), so it can exceed the click's own
  REST time.

Cells in the tables are medians per click over 5 rounds. With 5 samples a click's
p95 is its slowest round; the "All clicks" row pools all 100 samples.

### How the timings were checked

A traced warm-up pass (`PERF_TRACE=1`) was compared with Playwright's
screencast frames, which carry wall-clock times. For all 20 clicks the first
changed frame appears 2 to 31 ms after the harness's feedback time (one or two
frames at 60 Hz): `/clients` feedback 106 ms, first changed frame 112 ms;
`/vendors` 46 and 48 ms; "save new client" 3 ms for the disabled button and a
frame at 30 ms. In the frames, the old page is on screen until the response
arrives, then the new page appears at once. About 135 to 150 ms of motion
follows (see "Also observed").

### Reproduce

```sh
# one-time per worktree: isolated stack, build, raster helper (see .project-memory/TOOLS.md)
node scripts/worktree-env.mjs <free lane 1-6>
pnpm exec supabase start --workdir .local-stack --exclude studio,imgproxy,edge-runtime,logflare,vector,supavisor,realtime
# after migrations: update private.authentication_policy set totp_required=false
pnpm build:raster && pnpm build
cp -R .next/static .next/standalone/.next/static     # again after every rebuild

# serve like the desktop app, with the timing hook (synthetic stack only)
set -a; . ./.env.local; set +a
export OLLAMA_HOST=127.0.0.1:1 RESEND_API_KEY= OBSERP_MFA_OPTIONAL=1 OBSERP_DATA=$PWD/.local-stack/private-test-data
PERF_LOG=$PWD/.scratch/perf/server.jsonl NODE_OPTIONS="--require $PWD/scripts/perf/server-timing.cjs" \
  HOSTNAME=127.0.0.1 PORT=<lane app port> NODE_ENV=production node .next/standalone/server.js

# measure (5 recorded rounds; a 1-round smoke takes under a minute)
ERP_UI_SWEEP=1 PERF_ROUNDS=5 PERF_LABEL=normal pnpm exec playwright test -c scripts/perf/playwright.perf.config.ts clicks
ERP_UI_SWEEP=1 PERF_ROUNDS=5 PERF_LABEL=quiet  pnpm exec playwright test -c scripts/perf/playwright.perf.config.ts clicks

# tables, labels side by side
node scripts/perf/summarize.mjs .scratch/perf/normal.jsonl .scratch/perf/quiet.jsonl
node --test scripts/perf/summarize.test.mjs
```

Optional environment: `PERF_DEBUG=1` prints the first DOM changes of each click,
`PERF_TOPSQL=1` adds the three slowest SQL statements per click to the record,
`PERF_TRACE=1` writes a Playwright trace. The harness refuses to run unless
`.local-stack/isolation.json` names an isolated lane project, and it deletes the
clients it creates after every round so each round reads the same rows.

## Limitations

- **Fetch timing stops at response headers.** The server hook's per-call times
  are time to headers, not to the last byte. Request totals (the hook's `ms`) run
  to the end of the response, but a large or streamed body is under-counted in
  the per-call figures.
- **A DOM change is a proxy for visible feedback.** The first changed frame
  trails the DOM change by 2 to 31 ms; times are optimistic by about one frame.
  A DOM change that is not painted (off-screen, hidden) would also count.
  CSS-only responses such as `:active` styles are not seen, so a click that
  only changes style shows "no DOM change".
- **The seed is tiny** (5 clients, one workspace) and the machine is fast
  (M5 Max), so the client rarely blocked (0 long tasks) and per-row costs were
  hidden. The scale probe in finding F1 shows how much that hides. A real
  customer machine, a larger database or a remote Auth service will be slower.
- **Auth and the database are the local Supabase stack** (Kong in front of
  GoTrue and PostgREST, over Docker). Auth round trips of 18 to 28 ms here may
  differ from the desktop product's configuration.
- **First-visit costs are not measured.** Round 0 warms the server and is
  discarded, and a Ctrl K "first open" after a page load includes mounting the
  dialog because the harness reloads between groups.
- **The `normal` run was not under CI load.** The three self-hosted runners had
  no job running during it (the runners' newest worker logs are from 00:31 and
  `pgrep` found no `Runner.Worker`), and the load average was 1.7 to 2.4 on 18
  cores. So `normal` and `quiet` differ only by noise and by ambient activity
  (the macOS security scan and an open Activity Monitor were the top CPU users
  before `quiet`). Read the pair as a noise floor. A separate `busy` set, taken
  once this PR's `fast` job was running, covers CI load (see below), but it is one
  job on one day; heavier jobs or a longer pause of the runners may behave differently.
- **Data growth can confound runs.** An earlier pair of runs added six clients
  per run (the save-client click) and read about 1.5 ms more per added client, so
  the second run looked up to 20 ms slower on `/clients`, `/deals` and
  `/dashboard`. Both sets below were re-run after the harness started removing
  its clients each round.
- One machine, one browser, one day, 5 rounds per click.

## Results: normal against quiet

Cells read `normal / quiet`. Times are milliseconds. Feedback and settled are browser DOM times from the click; server, Auth, REST+RPC and SQL are medians per click.

| Click | Feedback p50 | Feedback p95 | Settled p50 | Settled p95 | Server p50 | Auth calls | Auth ms | REST+RPC calls | REST+RPC ms | SQL ms | Rounds | Timed out | No DOM change |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| open /clients | 81 / 79 | 82 / 79 | 84 / 81 | 85 / 82 | 69 / 67 | 1 / 1 | 25 / 25 | 8 / 8 | 42 / 42 | 23.5 / 22.7 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /deals | 85 / 86 | 87 / 88 | 88 / 88 | 89 / 91 | 73 / 73 | 1 / 1 | 25 / 25 | 10 / 10 | 79 / 81 | 51.5 / 53 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /quotes | 79 / 81 | 82 / 91 | 81 / 83 | 84 / 92 | 69 / 70 | 1 / 1 | 25 / 25 | 9 / 9 | 42 / 44 | 21.1 / 21.6 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /finance | 89 / 90 | 91 / 94 | 91 / 92 | 93 / 96 | 76 / 78 | 1 / 1 | 24 / 25 | 12 / 12 | 86 / 90 | 57.2 / 57.8 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /expenses | 60 / 60 | 60 / 62 | 61 / 60 | 61 / 63 | 51 / 51 | 1 / 1 | 24 / 24 | 8 / 8 | 38 / 38 | 203 / 208.3 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /inventory | 66 / 67 | 74 / 68 | 67 / 69 | 76 / 70 | 59 / 60 | 1 / 1 | 24 / 24 | 8 / 8 | 47 / 47 | 26.5 / 27.1 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /products | 65 / 68 | 68 / 71 | 67 / 70 | 71 / 74 | 56 / 59 | 1 / 1 | 22 / 25 | 5 / 5 | 28 / 31 | 17.7 / 17.9 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /purchases | 57 / 60 | 58 / 62 | 57 / 61 | 59 / 62 | 48 / 52 | 1 / 1 | 20 / 24 | 7 / 7 | 33 / 34 | 14.7 / 14.7 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /vendors | 54 / 53 | 55 / 55 | 54 / 54 | 56 / 55 | 47 / 46 | 1 / 1 | 24 / 25 | 6 / 6 | 22 / 22 | 6.9 / 7 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /projects | 69 / 64 | 72 / 73 | 71 / 66 | 74 / 75 | 61 / 58 | 1 / 1 | 24 / 23 | 7 / 7 | 36 / 32 | 188.1 / 192.5 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /reports | 86 / 88 | 94 / 91 | 86 / 88 | 94 / 91 | 75 / 77 | 1 / 1 | 23 / 24 | 17 / 17 | 140 / 143 | 126.8 / 126.6 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /settings | 88 / 86 | 92 / 91 | 196 / 194 | 202 / 200 | 110 / 108 | 6 / 6 | 118 / 118 | 16 / 16 | 49 / 48 | 10.4 / 10.2 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /chat | 63 / 63 | 65 / 65 | 184 / 181 | 186 / 185 | 118 / 116 | 13 / 13 | 248 / 247 | 20 / 20 | 70 / 73 | 37.9 / 37.2 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /dashboard | 91 / 85 | 92 / 88 | 93 / 87 | 94 / 88 | 115 / 115 | 7 / 7 | 131 / 129 | 29 / 29 | 215 / 209 | 311.5 / 320.3 | 5 / 5 | 0 / 0 | 0 / 0 |
| filter clients this month | 73 / 71 | 76 / 76 | 73 / 71 | 76 / 76 | 67 / 66 | 1 / 1 | 25 / 23 | 8 / 8 | 41 / 41 | 23 / 22.3 | 5 / 5 | 0 / 0 | 0 / 0 |
| open client record | 89 / 85 | 91 / 87 | 89 / 85 | 91 / 87 | 74 / 71 | 1 / 1 | 25 / 24 | 25 / 25 | 135 / 114 | 48.2 / 46.1 | 5 / 5 | 0 / 0 | 0 / 0 |
| open new client form | 49 / 49 | 51 / 50 | 49 / 49 | 51 / 50 | 37 / 37 | 1 / 1 | 24 / 23 | 4 / 4 | 11 / 11 | 2.7 / 2.7 | 5 / 5 | 0 / 0 | 0 / 0 |
| save new client | 3 / 3 | 3 / 3 | 206 / 210 | 212 / 217 | 190 / 192 | 8 / 8 | 154 / 154 | 55 / 55 | 208 / 207 | 50.6 / 53 | 5 / 5 | 0 / 0 | 0 / 0 |
| open search (Ctrl K) | 9 / 9 | 9 / 9 | 9 / 9 | 9 / 9 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 5 / 5 | 0 / 0 | 0 / 0 |
| toggle sidebar | 3 / 2 | 3 / 3 | 3 / 2 | 3 / 3 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 5 / 5 | 0 / 0 | 0 / 0 |
| **All clicks** | 69 / 68 | 91 / 90 | 76 / 75 | 199 / 195 | 66 / 66 | 1 / 1 | 24 / 25 | 8 / 8 | 42 / 43 | 24 / 25.3 | 100 / 100 | 0 / 0 | 0 / 0 |

- `normal`: 100 samples, 1-minute load average while running: mean 2.1, min 1.7, max 2.4.
- `quiet`: 100 samples, 1-minute load average while running: mean 2.1, min 1.6, max 2.4.


Each set is 5 recorded rounds after a discarded warm-up round (100 samples). Both sets
ran on identical data (5 clients, the harness removes the clients it creates).

**Run conditions**

| Set | Window | 1-minute load average (18 cores) | Runner state |
|---|---|---|---|
| `normal` | 01:02:28 to 01:04:47 on 2026-11-19 | 2.3 before, 2.1 after; mean 2.1 while running | 3 `Runner.Listener`, 0 `Runner.Worker` before and after |
| `quiet` | 01:05:21 to 01:07:39 | 2.1 before, 1.7 after; mean 2.1 while running | 3 runners stopped 01:04:56 to 01:07:39 (`./svc.sh stop` and `start` in `obserp-ci-runner`, `-2`, `-3`), 0 Workers when stopped; 3 Listeners and 3 `actions.runner` launchd agents back at 01:07:44 |

**Reading the tables**

- **Targets at seed size.** Feedback is under 100 ms for every click in both
  sets (the largest p95 is 94 ms, `/finance` in `quiet`), and every page switch
  settles under 300 ms (the largest p95 is 217 ms, "save new client"). The margin
  on feedback is 6 to 9 ms for `/finance`, `/reports`, `/dashboard`, `/quotes` and
  the client record.
- **Normal and quiet agree.** The p50 feedback differs by at most 6 ms per click
  and the pooled p95 is 91 against 90 ms. The runners were idle during `normal`,
  so this measures the noise floor, not the cost of CI work (see Limitations).
- **Three clicks are slower to settle than to respond**: `/settings` (feedback 88,
  settled 196 ms), `/chat` (63, 184 ms) and "save new client" (3, 206 ms). They
  start further requests; see F5 and F2.
- **SQL ms is not the click's own cost.** `/expenses` (203 ms) and `/projects`
  (188 ms) show SQL time far above their 38 and 36 ms of REST time because the
  5-second notification poll runs two 70 ms statements inside their windows.
- **No click went without a response**: every click changed the DOM and none hit
  the 15 s deadline.

### A third set under CI load (`busy`)

After the PR was pushed, its `fast` CI job started on `obserp-ci-runner` (one
`Runner.Worker` present before and after the set). The set ran from 01:10:50 to
01:13:06 with the 1-minute load average at 4.9 before, 12.6 after, and a mean of
16 (7.2 to 19.9) on 18 cores. Cells read `quiet / busy`; the load lines at the end
cover both sets.

Cells read `quiet / busy`. Times are milliseconds. Feedback and settled are browser DOM times from the click; server, Auth, REST+RPC and SQL are medians per click.

| Click | Feedback p50 | Feedback p95 | Settled p50 | Settled p95 | Server p50 | Auth calls | Auth ms | REST+RPC calls | REST+RPC ms | SQL ms | Rounds | Timed out | No DOM change |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| open /clients | 79 / 70 | 79 / 82 | 81 / 72 | 82 / 85 | 67 / 60 | 1 / 1 | 25 / 21 | 8 / 8 | 42 / 39 | 22.7 / 20.3 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /deals | 86 / 78 | 88 / 88 | 88 / 80 | 91 / 90 | 73 / 66 | 1 / 1 | 25 / 21 | 10 / 10 | 81 / 75 | 53 / 46.5 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /quotes | 81 / 74 | 91 / 77 | 83 / 75 | 92 / 78 | 70 / 64 | 1 / 1 | 25 / 20 | 9 / 9 | 44 / 41 | 21.6 / 18.3 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /finance | 90 / 86 | 94 / 91 | 92 / 88 | 96 / 93 | 78 / 75 | 1 / 1 | 25 / 21 | 12 / 12 | 90 / 90 | 57.8 / 51.8 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /expenses | 60 / 52 | 62 / 59 | 60 / 53 | 63 / 60 | 51 / 44 | 1 / 1 | 24 / 20 | 8 / 8 | 38 / 36 | 208.3 / 14.8 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /inventory | 67 / 58 | 68 / 66 | 69 / 59 | 70 / 66 | 60 / 53 | 1 / 1 | 24 / 20 | 8 / 8 | 47 / 45 | 27.1 / 23.7 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /products | 68 / 61 | 71 / 64 | 70 / 62 | 74 / 66 | 59 / 52 | 1 / 1 | 25 / 20 | 5 / 5 | 31 / 29 | 17.9 / 15.7 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /purchases | 60 / 58 | 62 / 67 | 61 / 58 | 62 / 68 | 52 / 51 | 1 / 1 | 24 / 25 | 7 / 7 | 34 / 32 | 14.7 / 13.7 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /vendors | 53 / 49 | 55 / 63 | 54 / 50 | 55 / 64 | 46 / 42 | 1 / 1 | 25 / 21 | 6 / 6 | 22 / 23 | 7 / 6.1 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /projects | 64 / 63 | 73 / 64 | 66 / 64 | 75 / 65 | 58 / 55 | 1 / 1 | 23 / 20 | 7 / 7 | 32 / 34 | 192.5 / 181.7 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /reports | 88 / 80 | 91 / 89 | 88 / 80 | 91 / 89 | 77 / 70 | 1 / 1 | 24 / 20 | 17 / 17 | 143 / 140 | 126.6 / 123.5 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /settings | 86 / 77 | 91 / 84 | 194 / 190 | 200 / 200 | 108 / 111 | 6 / 6 | 118 / 115 | 16 / 16 | 48 / 46 | 10.2 / 9.2 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /chat | 63 / 57 | 65 / 59 | 181 / 180 | 185 / 197 | 116 / 121 | 13 / 13 | 247 / 256 | 20 / 20 | 73 / 74 | 37.2 / 36.9 | 5 / 5 | 0 / 0 | 0 / 0 |
| open /dashboard | 85 / 80 | 88 / 85 | 87 / 80 | 88 / 87 | 115 / 126 | 7 / 7 | 129 / 137 | 29 / 29 | 209 / 208 | 320.3 / 118 | 5 / 5 | 0 / 0 | 0 / 0 |
| filter clients this month | 71 / 66 | 76 / 70 | 71 / 66 | 76 / 70 | 66 / 62 | 1 / 1 | 23 / 20 | 8 / 8 | 41 / 39 | 22.3 / 19.7 | 5 / 5 | 0 / 0 | 0 / 0 |
| open client record | 85 / 81 | 87 / 86 | 85 / 81 | 87 / 86 | 71 / 69 | 1 / 1 | 24 / 21 | 25 / 25 | 114 / 121 | 46.1 / 46.4 | 5 / 5 | 0 / 0 | 0 / 0 |
| open new client form | 49 / 43 | 50 / 54 | 49 / 43 | 50 / 54 | 37 / 33 | 1 / 1 | 23 / 20 | 4 / 4 | 11 / 12 | 2.7 / 2.4 | 5 / 5 | 0 / 0 | 0 / 0 |
| save new client | 3 / 3 | 3 / 4 | 210 / 217 | 217 / 221 | 192 / 201 | 8 / 8 | 154 / 160 | 55 / 55 | 207 / 219 | 53 / 56.1 | 5 / 5 | 0 / 0 | 0 / 0 |
| open search (Ctrl K) | 9 / 6 | 9 / 9 | 9 / 6 | 9 / 9 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 5 / 5 | 0 / 0 | 0 / 0 |
| toggle sidebar | 2 / 2 | 3 / 4 | 2 / 2 | 3 / 4 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 5 / 5 | 0 / 0 | 0 / 0 |
| **All clicks** | 68 / 63 | 90 / 86 | 75 / 70 | 195 / 200 | 66 / 60 | 1 / 1 | 25 / 21 | 8 / 8 | 43 / 41 | 25.3 / 20.6 | 100 / 100 | 0 / 0 | 0 / 0 |

- `quiet`: 100 samples, 1-minute load average while running: mean 2.1, min 1.6, max 2.4.
- `busy`: 100 samples, 1-minute load average while running: mean 16, min 7.2, max 19.9.

- **CI load did not slow the clicks.** Pooled feedback is 68 / 63 ms at p50 and
  90 / 86 ms at p95; settled p95 is 195 / 200 ms. No click was more than 12 ms
  slower at p95 (the largest are `/chat` settled, +12 ms, and `/vendors` feedback,
  +8 ms, on 5 rounds) and none timed out.
- **It was slightly faster.** Every page switch shows a p50 feedback 1 to 9 ms lower. A
  plausible cause is that an idle Apple-silicon machine runs the cores more slowly
  until work arrives; this was not investigated. Do not read it as "CI makes
  the app faster". Read it as "this 18-core Mac has enough headroom that CI
  does not disturb the click timings".
- The SQL ms spikes at `/expenses` and `/dashboard` in `quiet` (208 and 320 ms)
  and not in `busy` (15 and 118 ms) come from where the 5-second notification poll
  fell in the windows, which confirms that SQL ms includes background work.

## Where the time goes between click and settled

Typical page switch (`/clients`, 81 ms feedback, 68 ms server render):

| Step | Time |
|---|---:|
| Pointer down to request sent | 1 to 3 ms |
| Server: `getUser` 25 ms, then memberships, organization and permissions about 12 ms, then page data (the `clients` read 23 ms) | 68 ms |
| Response to DOM commit (RSC parse, React render and commit) | 10 to 15 ms |
| First changed frame | 2 to 31 ms later |
| Motion after the commit (sidebar highlight and similar transitions) | about 135 to 150 ms |

- **Client render and hydration are small here.** No click produced a long task.
  Feedback minus server time is 6 to 15 ms for every page switch without follow-up requests.
- **Waiting for the RSC payload is almost all of it.** The click sends one RSC
  request (no prefetch exists for sidebar links) and the page does not change
  until it returns. Nothing paints in between: no `loading.tsx`, no pending state.
- **Prefetching does not help.** The sidebar sets `prefetch={false}`. Other links
  prefetch (about 1,400 requests per 2.3 minutes, 5 ms each), but the routes are
  dynamic (`force-dynamic` layout), so the prefetch carries no page data.
- **Follow-up requests decide "settled" on three pages.** `/chat` (two server
  actions, about 110 ms each), `/settings` (`/api/mobile/serve`, 110 ms) and "save
  new client" (the action itself, then the new record's render).

Auth calls by request kind over the `normal` run (`getUser` is `GET /auth/v1/user`):

| Request kind | Requests | getUser per request | getUser ms per request | Other calls per request | Request p50 ms |
|---|---:|---:|---:|---:|---:|
| prefetch | 1383 | 0.1 | 1 | 0.1 | 5 |
| RSC render (soft navigation) | 114 | 1.0 | 23 | 12.1 | 62 |
| page | 41 | 0.5 | 10 | 8.2 | 5 |
| server action | 30 | 4.8 | 89 | 5.0 | 115 |
| route handler /api/desktop-window | 18 | 6.0 | 123 | 4.0 | 137 |
| route handler /api/mobile/serve | 6 | 5.0 | 94 | 3.0 | 108 |
| route handler /api/desktop-auth | 1 | 0.0 | 0 | 0.0 | 1 |

## Findings, ranked

Ranking is by expected gain toward the two targets (feedback under 100 ms, page switch under 300 ms p95) for a real workspace, not for the five-row seed. Each fix lists the files it would touch. F1, F4, F5, F6 and F7 touch files that no other finding touches, so Phase C can run them as separate PRs in parallel. F2 and F3 both change `lib/auth.ts` and `lib/account-profile.ts`: do F2 first and F3 on top of it.

### F1. Row-level security cost grows with every visible row (about 1.2 ms per row)

- **Evidence.** One-round probe with 225 `clients` rows (all one workspace, `PERF_TOPSQL=1`), against the same round with 25 rows:

  | Click | 25 rows: feedback / server / SQL | 225 rows: feedback / server / SQL |
  |---|---:|---:|
  | open /clients | 104 / 90 / 46 ms | 352 / 326 / 266 ms |
  | open /deals | 103 / 85 / 83 ms | 329 / 313 / 306 ms |
  | open /dashboard | 143 / 130 / 161 ms | 640 / 628 / 672 ms |
  | filter clients this month | 103 / 95 / 47 ms | 360 / 353 / 301 ms |
  | open client record (single row) | 81 / 68 / 45 ms | 83 / 70 / 49 ms |

  The slow statement is the plain `clients` read (`WITH pgrst_source AS (SELECT clients.id, clients.name ...)`): 23 ms at 5 rows, 43 ms at 25 rows, 264 ms at 225 rows (a fixed 15 ms plus about 1.1 ms per row), and 566 ms for the dashboard's `clients` count. The notification stream's `notifications` read costs 50 to 70 ms on a nearly empty table for the same reason. An `EXPLAIN ANALYZE` as the `authenticated` role with only a `sub` claim shows the helper functions inside the scan's filter and returns no rows in 0.2 ms, so the table and its indexes are not the cost. A plan for a query that a real member passes was not captured; do that first in Phase C, because the cause here is inferred from the policy text and the linear scaling.
- **Likely cause.** The `clients` policies (`select pg_policies where tablename = 'clients'`) include `guardrail_module_read` → `private.has_any_module(org_id, '{clients}')`, `module_view` → `private.has_module_action(org_id, private.module_for_table('clients', to_jsonb(clients.*)), 'access')`, `tenant_read` → `private.is_org_member(org_id)`, and `workspace_sso_session` → `private.workspace_sso_allowed(org_id)`. All are `STABLE SECURITY DEFINER` helpers called with the row's `org_id`, so Postgres calls them once per row, and `module_view` builds a `jsonb` copy of every row first. The `guardrail_*` policies come from `db/migrations/20261118010000_rls_module_guardrails.sql`.
- **Proposed fix.** Make each check independent of the row: have the helper return the set of org ids the caller may use for a module (one call, planned as an InitPlan) and write the policy as `org_id in (select private.module_org_ids('clients'))`; pass the constant table name instead of `to_jsonb(clients.*)` where the module does not depend on the row. Apply to every table that migration touched, keeping the existing denials (a pgTAP test per policy that checks a non-member and a member without the module still see no rows).
- **Expected gain.** Removes the per-row term: `/clients` at 225 rows from 326 ms to roughly the 25-row cost or better (about 60 ms server), `/dashboard` from 628 ms to about 100 ms. This is the only finding whose cost grows with data, so it decides whether the 300 ms target holds for a real customer.
- **Files.** New `db/migrations/<timestamp>_rls_module_policies_initplan.sql`, new `db/tests/rls_module_policy_scale.sql`, possibly `db/audit/` inventory expectations. No app code.

### F2. Five to six sequential Auth round trips in every server action and route handler

- **Evidence.** From the server hook over the normal run (`getUser` is `GET /auth/v1/user`):

  | Request kind | Requests | `getUser` per request | `getUser` ms per request | Request p50 |
  |---|---:|---:|---:|---:|
  | RSC render (soft navigation) | 114 | 1.0 | 23 | 62 ms |
  | server action | 30 | 4.8 | 89 | 115 ms |
  | `GET /api/desktop-window` | 18 | 6.0 | 123 | 137 ms |
  | `GET /api/mobile/serve` | 6 | 5.0 | 94 | 108 ms |

  Timeline of one `chat` action: `getUser` at +2, +21, +39, +58, +58 and +82 ms, each about 18 ms and each waiting for the last, then the first data call at +77 ms. "Save new client" is a 194 ms action of which 122 ms is six `getUser` calls.
- **Likely cause.** `getAuthenticatedUser` (`lib/auth.ts:33`) and `readCurrentAuthUserResult` (`lib/account-profile.ts:14`) rely on React `cache()`. `cache()` only memoizes during a React render; in a server action or route handler every call goes to the Auth server. The call sites in one handler are `getVerifiedApiContext` (`lib/auth.ts:222`, `:233`), `assuranceState` (`:127`, plus `mfa.getAuthenticatorAssuranceLevel(token)` at `:133`, which also calls `getUser`), `getOrgContext` (`:53`), `getAccountSegment` (`:101`) and `requireOrgContext` (`:162`, `:173`, `:176`).
- **Proposed fix.** A request-scoped memo that also works outside render, for example a `WeakMap` keyed by the request's `headers()` object (or an `AsyncLocalStorage` entered in the helpers), used by `readCurrentAuthUserResult`, `assuranceState`, `getOrgContext` and `getAccountSegment`. Keep `cache()` for renders. No change to what is verified.
- **Expected gain.** About 75 to 95 ms off every server action and handler: save new client 206 to about 115 ms, `/chat` settled 184 to about 110 ms, `/settings` settled 196 to about 115 ms, and the background handlers (`desktop-window`, `notifications/events` reconnect, `mobile/serve`) drop from about 120 ms to about 30 ms of Auth time each.
- **Files.** `lib/auth.ts`, `lib/account-profile.ts`, a new `lib/http/request-memo.ts`, and tests next to `lib/auth*.test.ts` and `lib/supabase/org-context.test.ts` (existing suites mock these helpers).

### F3. The render path waits on Auth, then on three serial lookups, before any page query

- **Evidence.** Each RSC render makes one `getUser` call (25 ms median, 37% of the 68 ms `/clients` render), then `memberships` and `profiles`, then `organizations`, then `my_permissions`. On `/clients` the first page-specific query starts at +39 ms of 68; on `/dashboard` at +40 ms of 81. In `/settings` the page then issues 15 calls one after another about 3.5 ms apart.
- **Likely cause.** `requireOrgContext` (`lib/auth.ts:161`) is a chain: `getAuthenticatedUser`, `assuranceState`, `getOrgContext` (memberships, then organizations), then `getPermissions` when a module is passed. Every page and the layout wait for the whole chain.
- **Proposed fix.** (a) Verify the session with `getClaims()` (already done in `lib/supabase/middleware.ts:72`) on read paths and keep `getUser()` for step-up and sensitive actions; needs an owner decision because it changes how fast a revoked session stops working. (b) One database function that returns membership, organization, role, permissions and segment in a single call. (c) `Promise.all` in `app/(app)/settings/page.tsx` and the loaders it calls.
- **Expected gain.** 25 to 35 ms off every render (`/clients` render 68 to about 40 ms), so feedback p50 69 to about 45 ms even before F4.
- **Files.** `lib/auth.ts`, `lib/account-profile.ts`, `lib/lang.ts`, `lib/display-mode-server.ts`, a new migration `db/migrations/<timestamp>_session_context.sql` with a pgTAP test, `app/(app)/settings/page.tsx`. Start after F2 lands.

### F4. Nothing changes on screen until the server answers

- **Evidence.** Feedback is the first meaningful DOM change after the click. For page switches it is 6 to 15 ms after the server finishes (`open /clients`: server 68 ms, feedback 81 ms), so feedback p50 is 69 ms overall, 49 to 91 ms per page, with p95 up to 94 ms. There is no margin: any page whose render grows by 10 ms breaks the 100 ms target. A Playwright trace agrees: the frames at −50 ms and +80 ms for `/clients` are identical, and the new page first appears at +112 ms (feedback 106 ms in that pass). "Save new client" shows its pending state at 3 ms because that form has one. The app has no `loading.tsx` (0 files under `app/`), no `useLinkStatus`, and sidebar links use `prefetch={false}` (`components/app-sidebar.tsx:72`). The sidebar highlight follows `usePathname()`, which changes only when the new page commits. Prefetches do not help either: 1,400 prefetch requests per 2.3 minutes of clicking, median 5 ms, return an empty shell because the routes are dynamic.
- **Likely cause.** No pending UI between the click and the first byte; the 100 ms target then depends on server time on every page, so any page over about 90 ms fails it.
- **Proposed fix.** Show a response on the click regardless of data: an optimistic active state and a pending indicator on the clicked sidebar item (`useLinkStatus` or local state set in the click handler), a thin route progress bar in the shell, and an `app/(app)/loading.tsx` skeleton so the shell streams before the page data.
- **Expected gain.** Feedback p50 69 to under 20 ms and p95 91 to under 30 ms for all page switches, independent of data size. It does not shorten "settled".
- **Files.** `components/app-sidebar.tsx`, new `app/(app)/loading.tsx`, new `components/chrome/nav-progress.tsx`, `app/(app)/layout.tsx` (mount point only), `app/globals.css`. Touches none of the F1 to F3 files.

### F5. Requests fired by the page itself after it opens

- **Evidence.** `/chat` settles at 184 ms although its page render finished at about 53 ms: two server actions follow, about 110 ms each, each with 5 to 6 `getUser` calls (`chat_my_threads` is one of them). `/settings` settles at 196 ms against 88 ms feedback because the page fetches `GET /api/mobile/serve` after mounting (5 `getUser`, 108 ms). `/dashboard` is followed by an action and a second internal request (`/assistant`, 12 calls, 108 ms). Leaving `/chat` posts `setChatTyping(channel, false)` from an unmount cleanup, a 110 ms action on every navigation away.
- **Likely cause.** `app/(app)/chat/_components/use-chat-live.ts:43-52` (`reloadThreads` on mount), `app/(app)/chat/_components/channel-view.tsx:110` (typing cleanup), `app/(app)/settings/_components/mobile-link.tsx` (fetch on mount).
- **Proposed fix.** Load the first threads in the page's own render, send the typing-off action only when typing was sent, and fetch the Tailscale readiness only when the mobile card is visible or after idle. F2 makes each of these about 90 ms cheaper first.
- **Expected gain.** With F2 as well, settled p50 for `/chat` 184 to about 65 ms (its render time) and `/settings` 196 to about 90 ms.
- **Files.** `app/(app)/chat/page.tsx`, `app/(app)/chat/_components/use-chat-live.ts`, `app/(app)/chat/_components/channel-view.tsx`, `app/(app)/settings/_components/mobile-link.tsx`, `app/api/mobile/serve/route.ts`.

### F6. Background traffic competes with the click

- **Evidence.** `/api/desktop-window` was called 18 times in 2.3 minutes (137 ms p50, 6 `getUser` each) from `components/chrome/use-fullscreen.ts`. `/api/notifications/events` ends after about 25 s and reconnects, repeating 6 `getUser` and 15 calls each time, and `components/notification-bell.tsx:25` sets the badge to `null` on every error, so it blinks. The stream also polls `notifications` every 5 s with two statements of 50 to 70 ms. In a one-click window these add 70 to 200 ms of SQL that does not belong to the click (`/expenses` shows 203 ms SQL against 38 ms of its own REST time).
- **Proposed fix.** Cache the desktop-window state in the page and probe on focus or fullscreen events only, keep the stream open longer and keep the last count when it reconnects, and fix the `notifications` read together with F1.
- **Expected gain.** Less contention and no badge flicker; no direct change to the click numbers on a quiet machine.
- **Files.** `components/chrome/use-fullscreen.ts`, `app/api/desktop-window/route.ts`, `app/api/notifications/events/route.ts`, `components/notification-bell.tsx`.

### F7. Heavy pages do a lot of work per render

- **Evidence.** `/dashboard`: 29 calls, an 81 ms render, 215 ms of cumulative REST and RPC time (the most of any page switch). `/reports`: 17 calls, 140 ms cumulative. `/finance`: 12 calls. The client record: 25 calls.
- **Proposed fix.** Run independent reads together, drop reads the first paint does not need, and move below-the-fold widgets behind Suspense once F4's `loading.tsx` exists.
- **Expected gain.** `/dashboard` render 81 to about 55 ms.
- **Files.** `app/(app)/dashboard/page.tsx`, `app/(app)/reports/page.tsx`, `app/(app)/finance/page.tsx` and their loaders.

### Also observed (not performance)

- **Client record layout.** At 1280x720 the `/clients/<id>` page shows its content column about 20 px wide, so the breadcrumb and title wrap one character per line (reproduced on a hard load of the page, not only after a soft navigation). Cause not investigated; it may be local to this build or this seed. It is the one page where "settled" does not mean "usable".
- **Motion after the commit.** About 135 to 150 ms of visual change follows the first change on every sidebar click (9 frames at 60 Hz in the trace). The only matching CSS is `duration-150` on the sidebar menu button (`components/ui/sidebar.tsx:479`). It does not block anything, but it uses half of a 300 ms budget if the target is "visually finished".

## Files in this change

- `scripts/perf/clicks.perf.ts`, `scripts/perf/probe.js`,
  `scripts/perf/playwright.perf.config.ts`: the click harness.
- `scripts/perf/server-timing.cjs`: the opt-in server hook (does nothing without `PERF_LOG`).
- `scripts/perf/summarize.mjs`, `scripts/perf/summarize.test.mjs`: tables and their test.
- `docs/perf/BASELINE.md`: this document.

---

## After Phase C (2026-11-19)

Phase D: the same harness, run again on `main` at `eb03924f` (after #828, the last Phase C PR), and the Phase B build
(`bf487956`) run again on the same machine the same afternoon. Nothing in the app was changed. The Phase B text above is kept as history.

### Summary

- **Both targets hold on synthetic data at all four data sets on this machine.** Feedback p95 is 4 ms over all 20 clicks and at most 11 ms for any click
  (target 100). The slowest page switch is `/clients` at 2,000 clients: 208 ms settled p95 (target 300). At 225 clients it is 70 ms, at the five-row seed
  57 ms, and with a chat history 107 ms (`/chat`).
- **The same-day Phase B build fails them.** At 225 clients 7 of 20 clicks miss the 100 ms feedback target and 4 of 17 page switches miss 300 ms
  (`/dashboard` settles at 631 ms p95, `/clients` at 386). At 2,000 clients `/clients` takes 6.9 s and `/dashboard` 3.5 s. With the chat history `/chat`
  settles at 680 ms.
- **What "feedback" means now.** On `main` the first visible change is F4's progress bar and pending state (2 ms p50 whatever the page costs), not the page.
  The target holds on every click by construction; how soon the page arrives is the settled column. Settled p50 is 37 ms (was 80) at seed size.
- **The cost no longer grows with row-level security**: `/clients` at 225 rows went from 332 ms of server time to 36 ms, and at 2,000 rows from 6,788 ms to 104 ms.
- **Auth is out of the render path on this stack**: 0 `getUser` calls per page render (was 1), 1 per server action (was 4.8) and none for the desktop-window probe (was 6).
  This holds only where tokens are asymmetric (ES256, as on the CLI stack measured here). The desktop bundle signs HS256, so its renders still call Auth; see gap 2.
- **Remaining gaps**, ranked below: the clients list renders every row (about 3,100 rows would reach 300 ms), the installed app's HS256 tokens, the notification poll's
  per-row policy helper, and scale that was only measured on `clients`.
- Nothing got slower in feedback, settled or server time. A few SQL-time and summed-call columns read higher; the reasons are in "Anything slower than Phase B".

### What was measured

Machine and software are the Phase B ones (Apple M5 Max, 18 cores, macOS 26.6.2, Node 24.20.0, Next.js 16.4.5, React 19.3.1, Playwright 1.65.0, production standalone build with
`scripts/perf/server-timing.cjs`, `ERP_UI_SWEEP=1`, 6 rounds of which round 0 is discarded). Differences from Phase B:

- **Two stacks, one lane, one after the other.** `main` ran on lane 1 (`erp-82199a8c8b-1`, all 333 migrations, Auth signing ES256). Then the stack was stopped and the Phase B commit,
  checked out as a detached worktree, ran on the same lane (`erp-f506d3c6f7-1`, its own 328 migrations, same ports). Each build ran against its own schema, so "before" has the
  per-row policies and "after" has F1, F1b and `session_context`. TOTP was switched off in both disposable databases, as in Phase B.
- **Four data sets**, each 5 recorded rounds on both builds except where noted:

  | Set | Data | How |
  |---|---|---|
  | seed | the 5 `db/seed.sql` clients, no chat | as Phase B |
  | 225 | 225 `clients` (5 seed + 220 `Scale client N`) | `scripts/perf/seed-clients.sql`, `-v total=225`, then `analyze` |
  | 2,000 | 2,000 `clients` (5 seed + 1,995) | the same file, `-v total=2000`. **The Phase B build ran 2 rounds**: each round takes minutes, so its p95 is the slower of 2 |
  | chat | 5 clients, 120 channel messages, 48 thread replies, 34 reactions | `scripts/perf/seed-chat.sql` (it also leaves about 340 `chat_message` notifications for the three demo members) |

  Only `clients` was scaled. The other lists (`deals`, `quotes`, `invoices` and so on) stay at seed size.
- **Load.** The Mac was not quiet and the runners were not paused (Phase B showed that normal and quiet agree within noise). The Phase B build's sets ran at a load 0.3 to 1.1 higher than
  `main`'s, which can only favour `main`; Phase B found load of this size moves the clicks by less than the noise:

  | Data | Build | Window (2026-11-19) | Samples | Mean 1-minute load average (18 cores) | Range |
  |---|---|---|---:|---:|---|
  | 5 clients | Phase B build | 15:27:37 to 15:29:58 | 100 | 5.2 | 4.5 to 6.7 |
  | 5 clients | `main` | 15:08:23 to 15:10:35 | 100 | 4.9 | 4.3 to 5.4 |
  | 225 clients | Phase B build | 15:29:58 to 15:32:34 | 100 | 5.2 | 4.7 to 6 |
  | 225 clients | `main` | 15:10:59 to 15:13:12 | 100 | 4.1 | 3.6 to 4.5 |
  | 2,000 clients | Phase B build | 15:32:42 to 15:35:44 | 40 | 4.5 | 3.9 to 5.3 |
  | 2,000 clients | `main` | 15:13:17 to 15:15:34 | 100 | 4.1 | 3.3 to 4.8 |
  | 5 clients + chat history | Phase B build | 15:35:50 to 15:38:12 | 100 | 5.3 | 4.4 to 7 |
  | 5 clients + chat history | `main` | 15:18:22 to 15:20:35 | 100 | 4.6 | 4 to 5.3 |

  Times are local (UTC+7). The first-attempt chat set on `main` ran by mistake on 2,000 clients plus chat history (a `VACUUM` error rolled back the delete); it was discarded and re-run.
- **A reproduction check.** The Phase B build, re-run here, matches the numbers recorded in Phase B within about 10% (higher load today, about 5 against 2):

  | Measure | Recorded in Phase B | Re-run today (Phase B build) |
  |---|---:|---:|
  | seed: `/clients` feedback / settled p50 | 81 / 84 | 82 / 85 |
  | seed: `/dashboard` | 91 / 93 | 91 / 92 |
  | seed: `/settings` | 88 / 196 | 96 / 216 |
  | seed: `/chat` | 63 / 184 | 67 / 197 |
  | seed: `save new client` | 3 / 206 | 2 / 230 |
  | seed: all 100 clicks, feedback p50 / p95 | 69 / 91 | 74 / 97 |
  | seed: all 100 clicks, settled p50 / p95 | 76 / 199 | 80 / 218 |
  | 225: `/clients` feedback / server / SQL ms (F1 probe, 1 round) | 352 / 326 / 266 | 358 / 332 / 268 (5 rounds) |
  | 225: `/deals` | 329 / 313 / 306 | 330 / 312 / 301 |
  | 225: `/dashboard` | 640 / 628 / 672 | 585 / 573 / 606 |
  | 225: `filter clients this month` | 360 / 353 / 301 | 336 / 329 / 266 |

- **The click now draws something at once.** With F4 the first meaningful DOM change after a click is the top progress bar (`components/chrome/nav-progress.tsx`) and the pending state on
  the sidebar item, so "feedback" is that, not the page. "Settled" is unchanged (the last meaningful DOM change, 500 ms quiet, no foreground request open) and is the page-switch measure.
  A "page switch" below means the 17 navigation clicks: the 14 sidebar pages, the clients filter, opening a client and opening the new-client form.
- **Raw data** for every table is available in Git revision `fdb71c7c7` at `docs/perf/data/phase-d/` (see "Files in this change (Phase D)").

### Merged since Phase B

| PR | What it changed |
|---|---|
| #815 | `test(go)`: the frozen Go port's tests stop following TypeScript changes. No app effect. |
| #816 | The click harness and the Phase B baseline (`bf487956`). |
| #817 F4 | Every link click answers in the same frame: progress bar and pending state before the server replies. |
| #818 F1 | Row-level security helpers are evaluated once per statement (a set of allowed org ids planned as an InitPlan), not once per row. |
| #821 F1b | Hardens F1: no `SET` clause on per-row helpers (it blocks inlining), pins in `db/audit/guardrails.sql`. |
| #819 F2 | One Auth lookup per request in server actions and route handlers (`lib/http/request-memo.ts`). |
| #820 F5 | `/chat`, `/settings` and `/dashboard` stop firing requests after they open. |
| #822 F5b | `/chat` and `/assistant` open with their first data already in the render. |
| #825 F6/F7 | The desktop-window probe reads on open, focus and after a resize burst only; the heavy pages start their reads together. |
| #826 | The client record's title column is no longer squeezed to 20 px; the team-chat language race in the e2e. |
| #827 | KAN-149 CRM (not performance). Its tables have known RLS and audit findings tracked separately; they do not touch the 20 clicks. |
| #828 F3 | A render verifies the token locally (`getClaims`) and loads the workspace in one database call (`public.session_context`). Asymmetric tokens only. |
| #829 | CI: no `setup-go` cache on self-hosted Macs. No app effect. |

### Results against the targets

Targets: feedback within 100 ms of every click, page switches within 300 ms at p95. A click's p95 over 5 rounds is its slowest round (over 2 rounds, the slower of two).
✓ passes its target, ✗ fails it.

| Data | Build | Rounds | Feedback p95, all 20 clicks | Slowest click feedback p95 | Settled p95, slowest page switch | Slowest click settled p95 | Feedback ≤ 100 ms | Page switch ≤ 300 ms p95 |
|---|---|---:|---:|---|---|---|---|---|
| 5 clients | Phase B build (`bf487956`) | 5 | 97 | 103 (/finance) | 218 (/settings) | 236 (save new client) | **FAIL** (1 of 20 clicks) | **pass** |
| 5 clients | `main` (`eb03924f`) | 5 | 4 | 10 (search (Ctrl K)) | 57 (/settings) | 120 (save new client) | **pass** | **pass** |
| 225 clients | Phase B build (`bf487956`) | 5 | 381 | 628 (/dashboard) | 631 (/dashboard) | 631 (/dashboard) | **FAIL** (7 of 20 clicks) | **FAIL** (4 of 17) |
| 225 clients | `main` (`eb03924f`) | 5 | 4 | 11 (search (Ctrl K)) | 70 (/clients) | 113 (save new client) | **pass** | **pass** |
| 2,000 clients | Phase B build (`bf487956`) | 2 | 6877 | 6963 (/clients) | 6982 (/clients) | 6982 (/clients) | **FAIL** (5 of 20 clicks) | **FAIL** (4 of 17) |
| 2,000 clients | `main` (`eb03924f`) | 5 | 4 | 11 (search (Ctrl K)) | 208 (/clients) | 208 (/clients) | **pass** | **pass** |
| 5 clients + chat history | Phase B build (`bf487956`) | 5 | 97 | 103 (/settings) | 680 (/chat) | 680 (/chat) | **FAIL** (2 of 20 clicks) | **FAIL** (1 of 17) |
| 5 clients + chat history | `main` (`eb03924f`) | 5 | 4 | 11 (search (Ctrl K)) | 107 (/chat) | 111 (save new client) | **pass** | **pass** |

#### Per click

Cells read `Phase B build → main`. Feedback target 100 ms:

| Click | 5 clients | 225 clients | 2,000 clients | 5 clients + chat history |
|---|---:|---:|---:|---:|
| open /clients | 88 ✓ → 2 ✓ | 381 ✗ → 3 ✓ | 6963 ✗ → 2 ✓ | 74 ✓ → 3 ✓ |
| open /deals | 96 ✓ → 2 ✓ | 340 ✗ → 3 ✓ | 1192 ✗ → 2 ✓ | 91 ✓ → 3 ✓ |
| open /quotes | 88 ✓ → 2 ✓ | 91 ✓ → 2 ✓ | 86 ✓ → 2 ✓ | 89 ✓ → 3 ✓ |
| open /finance | 103 ✗ → 2 ✓ | 102 ✗ → 2 ✓ | 100 ✓ → 2 ✓ | 98 ✓ → 3 ✓ |
| open /expenses | 67 ✓ → 3 ✓ | 80 ✓ → 2 ✓ | 63 ✓ → 2 ✓ | 65 ✓ → 2 ✓ |
| open /inventory | 75 ✓ → 3 ✓ | 74 ✓ → 2 ✓ | 70 ✓ → 3 ✓ | 70 ✓ → 2 ✓ |
| open /products | 75 ✓ → 2 ✓ | 75 ✓ → 2 ✓ | 76 ✓ → 2 ✓ | 76 ✓ → 2 ✓ |
| open /purchases | 67 ✓ → 2 ✓ | 64 ✓ → 2 ✓ | 64 ✓ → 3 ✓ | 67 ✓ → 2 ✓ |
| open /vendors | 64 ✓ → 2 ✓ | 61 ✓ → 2 ✓ | 60 ✓ → 3 ✓ | 62 ✓ → 2 ✓ |
| open /projects | 74 ✓ → 2 ✓ | 77 ✓ → 2 ✓ | 75 ✓ → 2 ✓ | 81 ✓ → 2 ✓ |
| open /reports | 95 ✓ → 2 ✓ | 101 ✗ → 2 ✓ | 98 ✓ → 3 ✓ | 93 ✓ → 2 ✓ |
| open /settings | 97 ✓ → 2 ✓ | 101 ✗ → 2 ✓ | 105 ✗ → 2 ✓ | 103 ✗ → 2 ✓ |
| open /chat | 71 ✓ → 2 ✓ | 71 ✓ → 2 ✓ | 68 ✓ → 3 ✓ | 76 ✓ → 2 ✓ |
| open /dashboard | 99 ✓ → 3 ✓ | 628 ✗ → 2 ✓ | 3451 ✗ → 2 ✓ | 103 ✗ → 2 ✓ |
| filter clients this month | 80 ✓ → 2 ✓ | 342 ✗ → 2 ✓ | 6894 ✗ → 1 ✓ | 70 ✓ → 1 ✓ |
| open client record | 96 ✓ → 2 ✓ | 97 ✓ → 2 ✓ | 100 ✓ → 3 ✓ | 95 ✓ → 1 ✓ |
| open new client form | 55 ✓ → 2 ✓ | 60 ✓ → 1 ✓ | 85 ✓ → 1 ✓ | 47 ✓ → 1 ✓ |
| save new client | 3 ✓ → 4 ✓ | 3 ✓ → 3 ✓ | 3 ✓ → 3 ✓ | 3 ✓ → 3 ✓ |
| open search (Ctrl K) | 10 ✓ → 10 ✓ | 10 ✓ → 11 ✓ | 10 ✓ → 11 ✓ | 10 ✓ → 11 ✓ |
| toggle sidebar | 3 ✓ → 4 ✓ | 4 ✓ → 4 ✓ | 3 ✓ → 4 ✓ | 4 ✓ → 4 ✓ |
| **All clicks** | 97 ✓ → 4 ✓ | 381 ✗ → 4 ✓ | 6877 ✗ → 4 ✓ | 97 ✓ → 4 ✓ |

Settled target 300 ms (for the 17 page switches; `save new client`, Ctrl K and the sidebar toggle are shown against the same line):

| Click | 5 clients | 225 clients | 2,000 clients | 5 clients + chat history |
|---|---:|---:|---:|---:|
| open /clients | 91 ✓ → 44 ✓ | 386 ✗ → 70 ✓ | 6982 ✗ → 208 ✓ | 75 ✓ → 43 ✓ |
| open /deals | 100 ✓ → 46 ✓ | 344 ✗ → 45 ✓ | 1197 ✗ → 59 ✓ | 95 ✓ → 42 ✓ |
| open /quotes | 89 ✓ → 50 ✓ | 92 ✓ → 53 ✓ | 88 ✓ → 48 ✓ | 90 ✓ → 49 ✓ |
| open /finance | 105 ✓ → 42 ✓ | 104 ✓ → 40 ✓ | 103 ✓ → 41 ✓ | 101 ✓ → 39 ✓ |
| open /expenses | 69 ✓ → 35 ✓ | 81 ✓ → 37 ✓ | 64 ✓ → 34 ✓ | 66 ✓ → 35 ✓ |
| open /inventory | 76 ✓ → 39 ✓ | 76 ✓ → 39 ✓ | 72 ✓ → 39 ✓ | 72 ✓ → 38 ✓ |
| open /products | 79 ✓ → 33 ✓ | 78 ✓ → 31 ✓ | 78 ✓ → 32 ✓ | 79 ✓ → 30 ✓ |
| open /purchases | 68 ✓ → 31 ✓ | 66 ✓ → 31 ✓ | 66 ✓ → 31 ✓ | 69 ✓ → 31 ✓ |
| open /vendors | 65 ✓ → 26 ✓ | 62 ✓ → 29 ✓ | 61 ✓ → 27 ✓ | 63 ✓ → 29 ✓ |
| open /projects | 76 ✓ → 40 ✓ | 79 ✓ → 38 ✓ | 78 ✓ → 37 ✓ | 83 ✓ → 38 ✓ |
| open /reports | 95 ✓ → 39 ✓ | 101 ✓ → 42 ✓ | 98 ✓ → 43 ✓ | 93 ✓ → 42 ✓ |
| open /settings | 218 ✓ → 57 ✓ | 225 ✓ → 56 ✓ | 226 ✓ → 55 ✓ | 228 ✓ → 54 ✓ |
| open /chat | 208 ✓ → 50 ✓ | 202 ✓ → 47 ✓ | 203 ✓ → 47 ✓ | 680 ✗ → 107 ✓ |
| open /dashboard | 99 ✓ → 44 ✓ | 631 ✗ → 45 ✓ | 3454 ✗ → 45 ✓ | 106 ✓ → 48 ✓ |
| filter clients this month | 80 ✓ → 34 ✓ | 342 ✗ → 47 ✓ | 6894 ✗ → 139 ✓ | 70 ✓ → 33 ✓ |
| open client record | 96 ✓ → 55 ✓ | 97 ✓ → 55 ✓ | 100 ✓ → 66 ✓ | 95 ✓ → 50 ✓ |
| open new client form | 55 ✓ → 36 ✓ | 60 ✓ → 39 ✓ | 85 ✓ → 48 ✓ | 47 ✓ → 36 ✓ |
| save new client | 236 ✓ → 120 ✓ | 239 ✓ → 113 ✓ | 231 ✓ → 114 ✓ | 240 ✓ → 111 ✓ |
| open search (Ctrl K) | 10 ✓ → 10 ✓ | 10 ✓ → 11 ✓ | 10 ✓ → 11 ✓ | 10 ✓ → 11 ✓ |
| toggle sidebar | 3 ✓ → 4 ✓ | 4 ✓ → 4 ✓ | 3 ✓ → 4 ✓ | 4 ✓ → 4 ✓ |
| **All clicks** | 218 ✓ → 57 ✓ | 386 ✗ → 70 ✓ | 6894 ✗ → 139 ✓ | 240 ✓ → 104 ✓ |

- **Every click passes both targets on `main` at every size.** The tightest are `/clients` at 2,000 rows (208 ms against 300) and `/chat` with history (107 ms).
- **Before**, with 225 clients: `/clients`, `/deals`, `/dashboard` and the filter miss 300 ms; at 2,000 clients they miss it by 4 to 23 times.
  The feedback column fails wherever the page itself takes over 100 ms. Even at seed size the old build sits at 93 to 105 ms on `/finance`, `/reports`, `/settings` and `/dashboard`
  in this run (Phase B recorded at most 94 ms at a load of about 2), so the 100 ms line was marginal there.
- The pooled feedback p95 on `main` is 4 ms because the harness's feedback is the progress bar; read it with the settled column.

### Before and after, in full

Seed size (5 clients), 5 rounds each. Cells read `before / after`; times are milliseconds; server, Auth, REST+RPC and SQL are medians per click.

| Click | Feedback p50 | Feedback p95 | Settled p50 | Settled p95 | Server p50 | Auth calls | Auth ms | REST+RPC calls | REST+RPC ms | SQL ms |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| open /clients | 82 / 2 | 88 / 2 | 85 / 42 | 91 / 44 | 71 / 26 | 1 / 0 | 26.4 / 0 | 8 / 5 | 42.5 / 21.4 | 22.6 / 6.3 |
| open /deals | 91 / 2 | 96 / 2 | 94 / 42 | 100 / 46 | 76 / 25 | 1 / 0 | 26.1 / 0 | 10 / 7 | 81.4 / 41.6 | 51.8 / 15 |
| open /quotes | 87 / 2 | 88 / 2 | 89 / 48 | 89 / 50 | 74 / 34 | 1 / 0 | 26 / 0 | 9 / 6 | 47.9 / 29.3 | 21.8 / 8.5 |
| open /finance | 101 / 2 | 103 / 2 | 104 / 39 | 105 / 42 | 88 / 23 | 1 / 0 | 26.9 / 0 | 12 / 9 | 98.1 / 52.3 | 57.8 / 17.2 |
| open /expenses | 65 / 2 | 67 / 3 | 67 / 33 | 69 / 35 | 55 / 23 | 1 / 0 | 26.3 / 0 | 8 / 5 | 38.9 / 36.6 | 67.7 / 33.4 |
| open /inventory | 73 / 2 | 75 / 3 | 75 / 37 | 76 / 39 | 64 / 26 | 1 / 0 | 26.7 / 0 | 8 / 5 | 49 / 34.9 | 26.9 / 17.9 |
| open /products | 74 / 2 | 75 / 2 | 77 / 32 | 79 / 33 | 65 / 19 | 1 / 0 | 27.1 / 0 | 5 / 2 | 32.4 / 12.4 | 18.3 / 4.4 |
| open /purchases | 65 / 2 | 67 / 2 | 67 / 30 | 68 / 31 | 57 / 20 | 1 / 0 | 26.4 / 0 | 7 / 4 | 33.3 / 24.1 | 14.9 / 9.4 |
| open /vendors | 60 / 2 | 64 / 2 | 61 / 25 | 65 / 26 | 51 / 16 | 1 / 0 | 26.1 / 0 | 6 / 3 | 23.1 / 13.7 | 7 / 3.9 |
| open /projects | 72 / 2 | 74 / 2 | 75 / 37 | 76 / 40 | 64 / 24 | 1 / 0 | 26.1 / 0 | 7 / 4 | 34.4 / 21 | 17 / 22.2 |
| open /reports | 94 / 2 | 95 / 2 | 94 / 38 | 95 / 39 | 82 / 25 | 1 / 0 | 25.9 / 0 | 17 / 14 | 148.6 / 95 | 126.9 / 33.6 |
| open /settings | 96 / 2 | 97 / 2 | 216 / 54 | 218 / 57 | 120 / 33 | 6 / 0 | 129.6 / 0 | 16 / 10 | 50 / 49.7 | 10.1 / 9.3 |
| open /chat | 67 / 2 | 71 / 2 | 197 / 47 | 208 / 50 | 126 / 26 | 13 / 0 | 271 / 0 | 20 / 11 | 75.4 / 74.5 | 38 / 49.2 |
| open /dashboard | 91 / 2 | 99 / 3 | 92 / 44 | 99 / 44 | 127 / 30 | 7 / 0 | 145 / 0 | 29 / 20 | 218.7 / 142.8 | 148.4 / 41.9 |
| filter clients this month | 78 / 1 | 80 / 2 | 78 / 33 | 80 / 34 | 73 / 28 | 1 / 0 | 25.2 / 0 | 8 / 5 | 40.6 / 21.2 | 22.5 / 5.6 |
| open client record | 89 / 1 | 96 / 2 | 89 / 53 | 96 / 55 | 77 / 35 | 1 / 0 | 26.2 / 0 | 25 / 22 | 123.1 / 120.5 | 48.1 / 41.1 |
| open new client form | 53 / 1 | 55 / 2 | 53 / 35 | 55 / 36 | 39 / 10 | 1 / 0 | 24.9 / 0 | 4 / 1 | 11.9 / 4.2 | 2.6 / 1.4 |
| save new client | 2 / 3 | 3 / 4 | 230 / 117 | 236 / 120 | 215 / 97 | 8 / 1 | 167 / 27.8 | 55 / 49 | 230.4 / 233.9 | 54.9 / 47.7 |
| open search (Ctrl K) | 9 / 10 | 10 / 10 | 9 / 10 | 10 / 10 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 |
| toggle sidebar | 3 / 4 | 3 / 4 | 3 / 4 | 3 / 4 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 |
| **All clicks** | 74 / 2 | 97 / 4 | 80 / 37 | 218 / 57 | 70 / 24 | 1 / 0 | 26.3 / 0 | 8 / 5 | 43.3 / 29.3 | 22.5 / 10.4 |

225 clients (the F1 probe), 5 rounds each:

| Click | Feedback p50 | Feedback p95 | Settled p50 | Settled p95 | Server p50 | Auth calls | Auth ms | REST+RPC calls | REST+RPC ms | SQL ms |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| open /clients | 358 / 3 | 381 / 3 | 363 / 65 | 386 / 70 | 332 / 36 | 1 / 0 | 27.4 / 0 | 8 / 5 | 289.1 / 23.7 | 267.7 / 7.6 |
| open /deals | 330 / 2 | 340 / 3 | 333 / 43 | 344 / 45 | 312 / 24 | 1 / 0 | 27 / 0 | 10 / 7 | 328.2 / 39.6 | 300.6 / 15.7 |
| open /quotes | 84 / 2 | 91 / 2 | 86 / 46 | 92 / 53 | 74 / 34 | 1 / 0 | 26.5 / 0 | 9 / 6 | 46.5 / 31 | 21.2 / 9.3 |
| open /finance | 95 / 2 | 102 / 2 | 98 / 39 | 104 / 40 | 83 / 23 | 1 / 0 | 27.3 / 0 | 12 / 9 | 89 / 51.7 | 56.4 / 17.8 |
| open /expenses | 64 / 2 | 80 / 2 | 65 / 32 | 81 / 37 | 56 / 22 | 1 / 0 | 26.3 / 0 | 8 / 5 | 37.1 / 31 | 15.4 / 33 |
| open /inventory | 73 / 2 | 74 / 2 | 74 / 37 | 76 / 39 | 64 / 26 | 1 / 0 | 26.2 / 0 | 8 / 5 | 49.7 / 33.2 | 25.6 / 18.8 |
| open /products | 73 / 2 | 75 / 2 | 76 / 30 | 78 / 31 | 62 / 17 | 1 / 0 | 25.5 / 0 | 5 / 2 | 32.1 / 11.2 | 18.1 / 4.7 |
| open /purchases | 62 / 2 | 64 / 2 | 63 / 30 | 66 / 31 | 53 / 20 | 1 / 0 | 26.1 / 0 | 7 / 4 | 34.6 / 25.1 | 14.8 / 9.5 |
| open /vendors | 58 / 2 | 61 / 2 | 59 / 26 | 62 / 29 | 51 / 17 | 1 / 0 | 27.2 / 0 | 6 / 3 | 23 / 14.2 | 67 / 4.2 |
| open /projects | 73 / 2 | 77 / 2 | 75 / 36 | 79 / 38 | 64 / 24 | 1 / 0 | 26.4 / 0 | 7 / 4 | 34.4 / 20.5 | 16.5 / 20.4 |
| open /reports | 96 / 2 | 101 / 2 | 96 / 38 | 101 / 42 | 82 / 25 | 1 / 0 | 27.1 / 0 | 17 / 14 | 148.6 / 90.4 | 126.9 / 33.2 |
| open /settings | 96 / 2 | 101 / 2 | 212 / 55 | 225 / 56 | 119 / 32 | 6 / 0 | 126.9 / 0 | 16 / 10 | 50.9 / 48 | 10.5 / 9.5 |
| open /chat | 68 / 2 | 71 / 2 | 197 / 46 | 202 / 47 | 129 / 27 | 13 / 0 | 271.8 / 0 | 20 / 11 | 77.3 / 79.7 | 38 / 49.3 |
| open /dashboard | 585 / 2 | 628 / 2 | 588 / 42 | 631 / 45 | 573 / 30 | 7 / 0 | 143.9 / 0 | 29 / 20 | 714 / 149.5 | 606.3 / 39.9 |
| filter clients this month | 336 / 1 | 342 / 2 | 336 / 46 | 342 / 47 | 329 / 37 | 1 / 0 | 25.3 / 0 | 8 / 5 | 286.8 / 21.9 | 265.8 / 6.9 |
| open client record | 93 / 1 | 97 / 2 | 93 / 53 | 97 / 55 | 77 / 34 | 1 / 0 | 25.9 / 0 | 25 / 22 | 122.3 / 124.4 | 47.4 / 43.1 |
| open new client form | 59 / 1 | 60 / 1 | 59 / 35 | 60 / 39 | 43 / 10 | 1 / 0 | 27.4 / 0 | 4 / 1 | 11.9 / 4.6 | 2.7 / 1.5 |
| save new client | 3 / 3 | 3 / 3 | 235 / 109 | 239 / 113 | 215 / 92 | 8 / 1 | 169 / 25.7 | 55 / 49 | 233.9 / 231.4 | 53.9 / 44.2 |
| open search (Ctrl K) | 10 / 9 | 10 / 11 | 10 / 9 | 10 / 11 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 |
| toggle sidebar | 3 / 3 | 4 / 4 | 3 / 3 | 4 / 4 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 | 0 / 0 |
| **All clicks** | 74 / 2 | 381 / 4 | 91 / 39 | 386 / 70 | 75 / 25 | 1 / 0 | 26.6 / 0 | 8 / 5 | 50.9 / 29.7 | 28 / 10.8 |

2,000 clients. Phase B build 2 rounds, `main` 5; only the clicks whose numbers move:

| Click | Feedback p50 | Feedback p95 | Settled p50 | Settled p95 | Server p50 | Auth calls | Auth ms | REST+RPC calls | REST+RPC ms | SQL ms |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| open /clients | 6875 / 2 | 6963 / 2 | 6894 / 207 | 6982 / 208 | 6788 / 104 | 1 / 0 | 27.5 / 0 | 10 / 7 | 6706.3 / 55.5 | 6711.7 / 31.3 |
| open /deals | 1190 / 2 | 1192 / 2 | 1196 / 55 | 1197 / 59 | 1165 / 27 | 1 / 0 | 27.6 / 0 | 10 / 7 | 1175.5 / 46.1 | 1152.2 / 17.3 |
| open /dashboard | 3382 / 2 | 3451 / 2 | 3385 / 44 | 3454 / 45 | 3369 / 31 | 7 / 0 | 147.4 / 0 | 29 / 20 | 3497.8 / 140.9 | 3407.8 / 42 |
| filter clients this month | 6877 / 1 | 6894 / 1 | 6877 / 136 | 6894 / 139 | 6859 / 118 | 1 / 0 | 25.7 / 0 | 10 / 7 | 6751.9 / 55.9 | 6757.8 / 33.5 |
| open client record | 100 / 3 | 100 / 3 | 100 / 61 | 100 / 66 | 74 / 33 | 1 / 0 | 27 / 0 | 25 / 22 | 114.1 / 123.8 | 46.7 / 41.7 |
| save new client | 2 / 3 | 3 / 3 | 230 / 107 | 231 / 114 | 212 / 92 | 8 / 1 | 170 / 27.2 | 55 / 49 | 205.9 / 231.7 | 49.3 / 45.3 |
| **All clicks** | 76 / 2 | 6877 / 4 | 88 / 42 | 6894 / 139 | 72 / 24 | 1 / 0 | 27.3 / 0 | 9 / 6 | 49.2 / 36.8 | 26.5 / 16 |

Chat history (5 clients, 168 messages), 5 rounds each; only the clicks that differ:

| Click | Feedback p50 | Feedback p95 | Settled p50 | Settled p95 | Server p50 | Auth calls | Auth ms | REST+RPC calls | REST+RPC ms | SQL ms |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| open /settings | 96 / 2 | 103 / 2 | 217 / 50 | 228 / 54 | 119 / 29 | 6 / 0 | 130.4 / 0 | 16 / 10 | 52.4 / 42.4 | 10.5 / 8.8 |
| open /chat | 72 / 2 | 76 / 2 | 678 / 103 | 680 / 107 | 307 / 42 | 13 / 0 | 281.9 / 0 | 23 / 12 | 400.5 / 100.7 | 347.6 / 74.3 |
| open /dashboard | 96 / 2 | 103 / 2 | 99 / 46 | 106 / 48 | 130 / 29 | 7 / 0 | 148.5 / 0 | 29 / 20 | 218.8 / 148.8 | 120.9 / 43 |
| save new client | 3 / 3 | 3 / 3 | 234 / 107 | 240 / 111 | 213 / 90 | 8 / 1 | 165.9 / 26.7 | 55 / 49 | 216.5 / 222.3 | 51 / 45.6 |
| **All clicks** | 71 / 2 | 97 / 4 | 75 / 36 | 240 / 104 | 64 / 24 | 1 / 0 | 26 / 0 | 8 / 5 | 39.4 / 29.7 | 25.1 / 11.2 |

- **F1 removed the data-size term.** On `main` `/clients` server time is 26 / 36 / 104 ms at 5 / 225 / 2,000 rows; the Phase B build had 71 / 332 / 6,788 ms. The Phase B build was worse than the
  linear estimate in finding F1 (1.2 ms a row): 3.6 ms a row between 225 and 2,000.
- **F3, with F1's cheaper policies and F7's shorter waterfalls**, takes 32 to 65 ms off the server time of a page render (`/clients` 71 → 26 ms at seed size; `/dashboard` 127 → 30 ms): no Auth round trip (26 ms)
  and one `session_context` call in place of three serial lookups (about 12 ms).
- **`/settings` and `/chat` settle with the page** instead of after follow-up calls: `/settings` 218 → 57 ms, `/chat` 208 → 50 ms at seed size and 680 → 107 ms with history.
- **`save new client`** is one 97 ms action (1 `getUser`, 28 ms) and two renders of the new record; it was 215 ms with 8 `getUser` calls (167 ms). It still makes 49 REST and RPC calls
  (9 `activities`, 3 `clients`, 3 `audit_log` reads among them) and settles at 107 to 120 ms.
- Where the browser spends time after the response grows with row count only on `/clients`: settled minus server time is 16 ms at seed, 29 ms at 225 and 103 ms at 2,000 rows, with one long task of 64 to 66 ms.

### Auth calls after

Auth calls by request kind over each build's seed-size set (the harness's whole window: the click traffic plus prefetches). `getUser` is `GET /auth/v1/user`; "other calls" are
PostgREST reads and RPCs. Cells read `Phase B build / main`; the numbers are from `scripts/perf/auth-calls.jq` over `.scratch/perf/server.jsonl`.

| Request kind | Requests | getUser per request | getUser ms per request | Other calls per request | Request p50 ms |
|---|---:|---:|---:|---:|---:|
| prefetch | 1458 / 1465 | 0 / 0 | 1 / 0 | 0.1 / 0 | 6 / 5 |
| RSC render (soft navigation) | 114 / 114 | 1 / **0** | 25 / **0** | 12.1 / 9.3 | 68 / 26 |
| page (hard load) | 43 / 41 | 0.5 / **0** | 12 / **0** | 7.8 / 6.8 | 31 / 7 |
| server action | 30 / 6 | 4.8 / **1** | 99 / **28** | 5 / 8 | 126 / 97 |
| route handler `/api/desktop-window` | 18 / 19 | 6 / **0** | 138 / **0** | 4 / 0 | 157 / 2 |
| route handler `/api/mobile/serve` | 6 / 0 | 5 / – | 105 / – | 3 / – | 120 / – |
| route handler `/api/desktop-auth` | 1 / 1 | 0 / 0 | 0 / 0 | 0 / 0 | 7 / 2 |

- The server-action row is not like for like: the Phase B build's 30 actions were 24 chat actions and 6 saves, `main`'s 6 are the saves. For the same click, `save new client`: 8 → 1 `getUser`,
  167 → 27 ms of Auth, 215 → 97 ms of request time.
- `/api/mobile/serve` is no longer called after `/settings` opens (F5). `/api/desktop-window` answers without a lookup when the server has no desktop helper (F6).
- **F3 applies only where tokens are asymmetric.** `supabase.auth.getClaims()` checks the signature locally for tokens signed with a key that has a `kid` (ES256: the Supabase CLI stack
  measured here). With a shared HS256 secret, which is how the desktop bundle's Auth server is configured (`GOTRUE_JWT_SECRET`), supabase-js asks Auth (`/auth/v1/user`) instead, so a
  render keeps one Auth round trip (about 25 ms in the Phase B build). F2's gains for server actions and route handlers do not depend on the key type. **Do not read the render
  numbers above as the installed desktop app's.** They were not measured on an HS256 stack. As an estimate only, add about 25 ms to each render's server time there; `/clients` at 2,000
  rows would still be near 235 ms settled. The reasoning is in `lib/session-context.ts:24` and `lib/supabase/middleware.ts:71`.

### Background traffic

`scripts/perf/background.perf.ts`, 150 s idle on `/dashboard`, chat-history data (5 clients, about 340 `chat_message` notifications for the three demo members), both builds on the same day:

| | Phase B build | `main` |
|---|---:|---:|
| `/api/desktop-window` requests while idle | 0 per minute | 0 per minute |
| `/api/desktop-window` reads for 5 resizes in one second | 3 | 0 |
| `/api/desktop-window` reads after a focus event | 0 | 1 |
| `/api/notifications/events` reconnects | 2 per minute (mean 26.9 s) | 2 per minute (mean 25.3 s) |
| Calls per stream request | 21 | 16 |
| `notifications` statements | 20 per minute | 21.6 per minute |
| Mean per `notifications` statement | **326 ms** | **43 ms** |
| Database time for the poll in 150 s | 16.3 s | 2.3 s |

Each poll statement is 7.6 times cheaper (database time in 150 s: 7 times), and idle background requests are 2 a minute (the stream reconnect, deliberate: `docs/notifications.md`). It is not cheap yet: see gap 3. Load average
was 3.2 to 4.1 across both runs.

### Remaining gaps, ranked

Ranked by closeness to a target for a real workspace, then by how sure the evidence is.

1. **`/clients` renders every client, so its time grows with row count.** At 5, 225 and 2,000 rows it settles at 42, 65 and 207 ms p50 (server 26, 36, 104 ms; REST calls 5, 5, 7 because
   `readAll` reads 1,000 rows a page). `filter clients this month` is 33, 46 and 136 ms. Settled grows about 0.08 ms a row, so the 300 ms line is near **3,100 rows** (a straight line through two measured points, not a
   measurement). The browser share is the larger part at 2,000 rows (103 ms after the response, one 65 ms long task) because the table has no paging.
   *Where:* `app/(app)/clients/page.tsx:57-70` (`readAll` of all rows with `deals(count)`, then `matchesFacets` in JavaScript over all of them) and the row render below it (`:118-160`);
   `lib/supabase/read-all.ts` (`PAGE_ROWS = 1000`). *Not done here:* paging or a row window needs a product choice because search and facets filter in JS over the full set.
   Other list pages probably follow the same pattern; they were not scaled (gap 4).
2. **The installed desktop app keeps an Auth round trip on every render (HS256).** Expected +25 ms per render and none of F3's saving, per the Auth section; not measured.
   *Where:* `lib/session-context.ts:119` (`renderSessionContext`); the key type is the desktop bundle's Auth configuration (`GOTRUE_JWT_SECRET`, per the comment at `lib/session-context.ts:24`). A real measurement needs a stack signing HS256;
   moving the desktop Auth server to an asymmetric key would remove it.
3. **The notification poll still scans per row.** 43 ms per statement at 126 notifications for one member (5.5 ms on a nearly empty table in F6/F7), 21.6 statements a minute: 2.3 s of
   database time per 150 s. The plan (`EXPLAIN ANALYZE` as the owner with an aal2 token's claims) is a Seq Scan that calls `private.notification_source_allowed(org_id, event)` once per row: 15 ms for 126 rows,
   about 0.1 ms a row. The helper is `STABLE SECURITY DEFINER` with `SET search_path`, which blocks inlining, and runs three `exists` subqueries. It does not slow a click directly (it runs on its own request),
   but it lands inside click windows (SQL ms of `/expenses` and `/projects` in the chat set) and grows with every notification a member keeps.
   *Where:* `db/migrations/20261201150000_notification_completion.sql:120-127` (the helper and the `notification_source_access` policy), read by `app/api/notifications/events/route.ts`.
   *Fix to consider (not applied):* the F1 recipe, a once-per-statement set of the (org, event) pairs the member may see.
4. **Scale was measured on `clients` only.** The five-row lists (`deals`, `quotes`, `invoices`, `expenses` and so on) were not grown, so "both targets hold at 2,000 rows" is a statement about
   the clients list and the pages that read it (`/dashboard` stayed at 45 ms with 2,000 clients). F1's initplan policies cover the tables the guardrail migration touched; a per-table scale run
   would show whether any is still per row.
5. **`save new client` and `/chat` with history have the least headroom among the rest** (111 to 120 ms and 107 ms settled; 40% and 36% of the budget). Save makes 3 server requests and 49 REST and RPC
   calls; `/chat` makes 12 calls and 42 ms of server time. Neither is near a target.
6. **Not measured:** first-visit and cold-server costs, other browsers, a slower machine, a remote Auth or database, and the 100 ms target as people perceive it (the first changed frame trails the DOM change by 2 to 31 ms).

### Anything slower than Phase B

- **Feedback, settled and server time, Auth time and call counts: nothing.** Every click in every set was compared; none is higher on `main` by more than 5% and 3 ms.
- **SQL ms, which includes any statement that lands in the click's window**, is higher on three clicks (compared with more than 5% and 3 ms): `/chat` 38 → 49 ms at seed size (+11 ms, +29%, while its server time fell 126 → 26 ms; cause not
  investigated), and `/expenses` and `/projects` in the 225, 2,000 and chat sets (for example `/expenses` 15 → 108 ms in the chat set). The latter is where the 5-second notification poll falls:
  the harness repeats at a fixed period, so where the poll lands is the same from round to round within a run and differs between runs (in Phase B `/expenses` read 203 ms in two runs and 15 ms in the third).
  Each poll statement is 7.6 times cheaper than in the Phase B build (see above).
  With the chat history `/chat`'s own SQL time fell 348 → 74 ms.
- **Cumulative REST+RPC ms** (the sum of call times, which now overlap) is higher on two clicks at 2,000 rows: `open client record` 114 → 124 ms and `save new client` 206 → 232 ms. By the clock the clicks are faster
  (100 → 61 ms and 230 → 107 ms settled), and at seed size the sums are equal (123 → 121, 230 → 234 ms).

### Reproduce (Phase D)

```sh
# Historical note: the Docker stack from this archived run is retired; use the native PG16 stack below.
sh .github/scripts/pg-stack.sh start
.local-stack/bin/psql -X -U postgres -d postgres -c "update private.authentication_policy set totp_required=false"
# then build the app and run the perf suite against the isolated stack

seed()  { .local-stack/bin/psql -X -q -U postgres -d postgres -v ON_ERROR_STOP=1 "$@"; }
sql()   { .local-stack/bin/psql -X -q -t -A -U postgres -d postgres -c "$1"; }       # one statement per call (VACUUM cannot share a transaction)
run()   { ERP_UI_SWEEP=1 PERF_ROUNDS=5 PERF_LABEL=$1 pnpm exec playwright test -c scripts/perf/playwright.perf.config.ts clicks; }

run after-seed                                                    # (a) the seed only
seed -v total=225  < scripts/perf/seed-clients.sql; sql "analyze public.clients"; run after-225     # (b)
seed -v total=2000 < scripts/perf/seed-clients.sql; sql "analyze public.clients"; run after-2000    # (c)
sql "delete from public.clients where name like 'Scale client %'"; sql "vacuum analyze public.clients"
seed < scripts/perf/seed-chat.sql; run after-chat                 # (d) open /chat once first, as the file says

PERF_LABEL=after PERF_IDLE_SECONDS=150 ERP_UI_SWEEP=1 pnpm exec playwright test -c scripts/perf/playwright.perf.config.ts background
node scripts/perf/summarize.mjs .scratch/perf/after-seed.jsonl     # or several files side by side
jq -s -r --argjson from <ms> --argjson to <ms> -f scripts/perf/auth-calls.jq .scratch/perf/server.jsonl

# the Phase B build on the same machine (a detached worktree on the same lane, after stopping the first stack)
git worktree add --detach <dir> bf487956 && cd <dir> && pnpm install --frozen-lockfile
sh .github/scripts/pg-stack.sh start   # then the block above; copy scripts/perf/background.perf.ts in to run it, and seed-*.sql by path
```

Stop only your own processes (the server by PID, the stack with `sh .github/scripts/pg-stack.sh stop`); never `pkill` or `killall`.

### Limits of this run

- One machine (an M5 Max), one browser, one afternoon, 5 rounds per click (2 for the Phase B build at 2,000 rows). A click's p95 is its slowest round.
- A real desktop install differs in three known ways: HS256 tokens (gap 2), its own Auth and database configuration, and real workspace data.
- The seed rows are synthetic and uniform: 1,995 `Scale client` rows share an industry, source and owner, so the clients facets and sorting see no variety.
- The synthetic stack logs `Scheduled post dispatcher could not complete (n in a row)` once a minute (`lib/crm-publishing/dispatch.ts:58`, from #827): it has no Meta page to publish to.
  It adds one worker call a minute and does not touch the clicks; it is noise in `server.out`.
- A DOM change is still a proxy for what a person sees (see Phase B's Limitations); with F4 the proxy is the progress bar.

### Files in this change (Phase D)

- `docs/perf/BASELINE.md`: this section.
- `scripts/perf/seed-clients.sql`: tops the demo workspace up to a client count (sets 225 and 2,000).
- `scripts/perf/auth-calls.jq`: the Auth calls table from the server hook's log.
- `docs/perf/data/phase-d/`: the raw per-click records of every set above (`before-*` is the Phase B build, `after-*` is `main`) and the two background runs. Every table in this section
  comes from them: `node scripts/perf/summarize.mjs docs/perf/data/phase-d/before-225.jsonl docs/perf/data/phase-d/after-225.jsonl`. The server hook's logs (2 MB each) are not kept.
