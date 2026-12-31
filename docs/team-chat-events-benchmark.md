# Team chat event stream benchmark

Issue #748. Measured on 2026-11-18 against an isolated local Supabase stack and `next dev`, with fake data only.

## Result

The cost came from what each poll reads, not from polling once per second. Each open tab calls `chat_overview` every second and `chat_activity_unread` every fifth second. Both were security invoker functions, so Postgres ran the chat read policies (`has_any_module`, `workspace_sso_allowed`, `has_module_action(module_for_table(...))`) for every `chat_messages` row they scanned. That cost about 2 ms per row on this host. The overview's newest-message lookup also sorted the whole channel, because `order by created_at desc, id desc` did not match any index.

Migration `20261202096000_chat_read_rpcs_definer.sql` makes both functions security definer. They check the same policy conditions once per call, then read the caller's own channels without row policies. It also adds `chat_messages_latest_idx`, which matches the overview's order. [`chat_read_rpcs.sql`](../db/tests/chat_read_rpcs.sql) shows that for eight fixture users the results equal the invoker versions. The fixtures include a member of only some channels, a view-only role, a deactivated member, a role without chat and another workspace.

After that change, polling holds the expected latency (one tick plus the query) at 50 streams in one workspace and at 100 streams across four workspaces. The stream keeps polling; a shared fan-out was not added. `LISTEN/NOTIFY` would also need a direct database connection from the Node server. Each change still needs a per-member overview, because unread counts depend on the reader.

The stream now also ends as soon as a removed or deactivated member's overview comes back empty and their membership row is gone. It no longer waits for the 25-second reconnect.

## Per-call cost

One member, 5 channels, the history per channel shown, run inside a rolled-back transaction on the lane database:

| History per channel | `chat_overview` before | after | `chat_activity_unread` before | after |
| ---: | ---: | ---: | ---: | ---: |
| 100 | 2,520 ms | 40 ms | 930 ms | 7 ms |
| 500 | 9,600 ms | 60–77 ms | 5,600 ms | 9 ms |
| 2,000 | 32,000–33,000 ms | 37–43 ms | 13,800 ms | 9 ms |

For comparison, the old overview body run as superuser (no row policies) took 31 ms at 2,000 messages per channel.

## Stream load

`node scripts/bench/chat-events.mjs` creates N workspaces with M members, opens one real `/chat/events` stream per member through the running app, and makes one member post every 3 s (±25%) in each workspace. It reports the following:

- **Queries/s:** application statements per second from `pg_stat_statements`. These are the PostgREST and Auth statements, without PostgREST's `set_config` preambles.
- **DB ms/s:** total statement execution time per second of wall time.
- **Latency:** time from the post until each other member's stream delivers a `sync` event naming that message as the channel's latest.
- **Removal close:** after the measured window, one member is removed. This is the time until that member's open stream ends, and the status of its reconnect.

All runs: 5 channels, 30 s warm-up, 60 s window. The host was shared with other agents' stacks; the 1-minute load average during each run is shown.

| Run | Workspaces × streams | History | Queries/s | Overview calls/s | DB ms/s | Latency p50 / p95 / p99 | Removal close | Host load |
| --- | --- | ---: | ---: | ---: | ---: | --- | --- | --- |
| Before | 1 × 10 | 100 | 30 | 2.3 | 6,906 | 4.4 s / 6.3 s / 7.4 s | 18.9 s, then 403 | 28–59 |
| Before | 1 × 50 | 100 | 76 | 2.4 | 9,758 | 10.6 s / 19.2 s / 24.4 s | 13.9 s | 56–91 |
| After | 1 × 10 | 100 | 43 | 9.0 | 361 | 0.49 s / 1.08 s / 1.12 s | 1.0 s, then 403 | 25–35 |
| After | 1 × 50 | 100 | 204 | 40.9 | 3,327 | 0.70 s / 2.24 s / 2.80 s | 0.7 s, then 403 | 35–44 |
| After | 1 × 50 | 2,000 | 211 | 44.5 | 2,403 | 0.62 s / 1.17 s / 1.94 s | 1.0 s, then 403 | 26–39 |
| After | 4 × 25 | 500 | 428 | 86.0 | 4,520 | 0.63 s / 1.36 s / 2.08 s | 0.6 s, then 403 | 26–50 |

How to read the table:

- **Queries/s before is lower only because streams stalled.** One overview call took longer than the one-second tick, so 10 or 50 streams completed about 2.4 overview calls per second instead of 10 or 50, and the database was saturated. After the change, each stream completes close to one overview per second. The rate per stream is about 4 statements per second: overview and typing every tick, plus six reads every fifth tick and the reconnect checks.
- **The before runs used the 100-message history only.** At 2,000 messages per channel one overview call (32 s) outlives the 25-second stream, so a tab would get no `sync` event at all.
- **The 1 × 50 removal reconnect status was not recorded.** The probe read a stale status under load. It was fixed before the after runs.

## Remaining cost

`chat_presence` is now the largest item. It is read through PostgREST every fifth tick, and its read policies run per row, so each read costs O(members): about 175 ms at 50 members, 1.6 s of DB time per second for 50 streams. The same once-per-call check, in a presence RPC, would remove it. That needs its own change and review. Postgres execution time also includes the load from other stacks on this shared host, so absolute DB ms/s is an upper bound.

## Run it

Use a disposable stack only. The script refuses non-loopback URLs, needs `private.authentication_policy.totp_required=false`, and deletes the workspaces and accounts it created.

```sh
eval "$(supabase status -o env --workdir <stack>)"   # API_URL ANON_KEY SERVICE_ROLE_KEY JWT_SECRET
OBSERP_MFA_OPTIONAL=1 NEXT_PUBLIC_SUPABASE_URL=$API_URL NEXT_PUBLIC_SUPABASE_ANON_KEY=$ANON_KEY \
  npx next dev -p 3205 -H 127.0.0.1 &
node scripts/bench/chat-events.mjs \
  --app http://127.0.0.1:3205 --workspaces 1 --streams 50 --channels 5 --history 2000 --seconds 60
```

Members' sessions are minted for the stack's own JWT secret, so the run does not hit the Auth sign-in rate limit. The JSON output lists every statement kind per second with its execution time.
