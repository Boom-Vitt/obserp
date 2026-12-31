"""Check one serial UI test's metadata-only upstream log, starting at LINE_OFFSET."""
import argparse
import json
import re
from pathlib import Path

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("log", type=Path)
parser.add_argument("line_offset", type=int)
parser.add_argument("phase", choices=["healthy", "revoked"])
args = parser.parse_args()
events = []
for line in args.log.read_text().splitlines()[args.line_offset:]:
    match = re.search(r" request (\w+) (/\S*) (\d{3}) session_cookie=(true|false)$", line)
    if match:
        method, path, status, cookie = match.groups()
        events.append((method, path, int(status), cookie == "true"))

session_ok = ("GET", "/api/auth/session", 200, True)
if args.phase == "healthy":
    login = next(i for i, e in enumerate(events) if e[:3] == ("POST", "/api/auth/login", 200))
    signed_out = [e[:3] for e in events[:login] if e[2] == 401]
    assert signed_out in ([], [("GET", "/api/auth/session", 401)]), signed_out
    after = events[login + 1:]
    assert session_ok in after, "Cold launch did not authenticate the stored cookie"
    assert ("GET", "/api/v2/workspace/brand", 200, True) in after[after.index(session_ok) + 1:], after
    assert all(e[2] != 401 for e in after), after
else:
    denied = ("GET", "/api/auth/session", 401, True)
    assert [e for e in events if e[2] == 401] == [denied], events
    assert session_ok in events[:events.index(denied)], events

print(json.dumps({"phase": args.phase, "unexpected_401": 0, "events": [
    dict(method=m, path=p, status=s, session_cookie=c) for m, p, s, c in events
]}, indent=2))
