#!/bin/sh
# Retry an apt-get install the same way as the desktop and installer workflows.
# Later attempts point the runner DNS at 1.1.1.1 and 8.8.8.8 when the Ubuntu
# mirror name does not resolve.
set -eu
if [ "$#" -eq 0 ]; then
  echo "usage: apt-install.sh package..." >&2
  exit 2
fi
echo 'Acquire::Retries "5";' | sudo tee /etc/apt/apt.conf.d/80-retries >/dev/null
for attempt in 1 2 3; do
  if [ "$attempt" -gt 1 ]; then
    printf 'nameserver 1.1.1.1\nnameserver 8.8.8.8\n' | sudo tee /etc/resolv.conf >/dev/null || true
  fi
  if sudo apt-get update && sudo DEBIAN_FRONTEND=noninteractive timeout 600 apt-get install -y "$@"; then
    exit 0
  fi
  echo "apt install attempt $attempt failed" >&2
  if [ "$attempt" -eq 3 ]; then
    exit 1
  fi
  sleep $((attempt * 15))
done
