# Auth and data calls per request kind, from the server hook's log (docs/archive/perf/BASELINE.md, "Auth calls").
# `getUser` is GET /auth/v1/user; "other calls" are everything that is not an /auth/v1/ call (PostgREST reads and RPCs).
# Streams (/api/notifications/events, /chat/events) and Next's own assets are left out. Pass the window as epoch milliseconds:
#
#   jq -s -r --argjson from <start ms> --argjson to <end ms> -f scripts/perf/auth-calls.jq .scratch/perf/server.jsonl
#
# For a window taken from a set's start and end times: from=$(( $(date -j -f "%Y-%m-%d %H:%M:%S" "2026-11-19 15:08:23" +%s) * 1000 ))
def med: sort | if length == 0 then 0 else .[(length - 1) / 2 | floor] end;
def kindname:
  if .kind == "rsc" then "RSC render (soft navigation)"
  elif .kind == "action" then "server action"
  elif .kind == "prefetch" then "prefetch"
  elif .kind == "page" and (.path | startswith("/api/")) then "route handler \(.path)"
  elif .kind == "page" then "page (hard load)"
  else .kind end;
map(select(.at >= $from and .at <= $to and (.path | test("^/(_next|api/notifications/events|chat/events)") | not)))
| map(. + {
    label: kindname,
    users: ([.calls[] | select(.path == "/auth/v1/user")] | length),
    usersMs: ([.calls[] | select(.path == "/auth/v1/user") | .ms] | add // 0),
    other: ([.calls[] | select(.path | startswith("/auth/v1/") | not)] | length)
  })
| group_by(.label)
| map({label: .[0].label, n: length, users: (map(.users) | add / length), usersMs: (map(.usersMs) | add / length), other: (map(.other) | add / length), p50: (map(.ms) | med)})
| sort_by(-.n)
| ["| Request kind | Requests | getUser per request | getUser ms per request | Other calls per request | Request p50 ms |", "|---|---:|---:|---:|---:|---:|"]
  + map("| \(.label) | \(.n) | \(.users * 10 | round / 10) | \(.usersMs | round) | \(.other * 10 | round / 10) | \(.p50 | round) |")
| .[]
