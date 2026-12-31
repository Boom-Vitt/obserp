#!/bin/sh
# Report whether this machine's Tailscale is Running, so a stopped one shows up next to the
# CI job that ran beside it on the shared Mac Studio (the owner's services depend on it).
#
#   tailscale-guard.sh before   at the start of a job
#   tailscale-guard.sh after    at the end of a job
#
# Only a warning annotation, never a failure: a person at the Mac may quit Tailscale while a
# job runs. Read-only: it runs `status --json` and nothing else, never starts, stops, logs
# in or serves. A machine without Tailscale has nothing to report. Jobs themselves never run
# Tailscale: they set OBSERP_TAILSCALE_CLI=none, which this script ignores.
set -u
mode=${1:-after}
case "$mode" in before|after) ;; *) echo "usage: tailscale-guard.sh before|after" >&2; exit 2 ;; esac

found=
for cli in ${TAILSCALE_GUARD_CLIS:-tailscale /Applications/Tailscale.app/Contents/MacOS/Tailscale}; do
  case "$cli" in
    /*) [ -x "$cli" ] || continue ;;
    *) command -v "$cli" >/dev/null 2>&1 || continue ;;
  esac
  found=$cli
  break
done
if [ -z "$found" ]; then
  echo "Tailscale is not installed here; nothing to guard."
  exit 0
fi

# The macOS app binary acts as the CLI only with this flag, as the ERP's own lookups set it.
state=$(TAILSCALE_BE_CLI=1 "$found" status --json 2>/dev/null | sed -n 's/^ *"BackendState": *"\([A-Za-z]*\)".*/\1/p' | head -n 1)
if [ "$state" = Running ]; then
  echo "Tailscale is Running."
  exit 0
fi
message="Tailscale on this machine is not Running (BackendState: ${state:-unreadable, the app or its service may be stopped})."
if [ "$mode" = after ]; then
  echo "::warning title=Tailscale not running after the job::$message Not caused by the job unless it ran Tailscale; check the Mac."
else
  echo "::warning title=Tailscale not running before the job::$message"
fi
exit 0
