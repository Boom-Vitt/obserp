#!/bin/sh
set -eu

root=${1:-/}
root=${root%/}
# shellcheck source=/dev/null
. "$root/etc/os-release"
if [ "${ID:-}" != ubuntu ] || [ -z "${VERSION_CODENAME:-}" ]; then
  printf '%s\n' 'Expected Ubuntu with VERSION_CODENAME in /etc/os-release' >&2
  exit 1
fi

architecture=$(dpkg --print-architecture)
case "$architecture" in
  amd64|amd64v3) mirror=https://mirrors.mit.edu/ubuntu ;;
  arm64) mirror=https://mirrors.mit.edu/ubuntu-ports ;;
  *) printf 'Unsupported Ubuntu architecture: %s\n' "$architecture" >&2; exit 1 ;;
esac

ubuntu_url='https?://(([[:alnum:]-]+\.)?archive\.ubuntu\.com|security\.ubuntu\.com|ports\.ubuntu\.com)/ubuntu(-ports)?'
fallback=0
for file in "$root"/etc/apt/*.sources "$root"/etc/apt/*.list \
  "$root"/etc/apt/sources.list.d/*.sources "$root"/etc/apt/sources.list.d/*.list \
  "$root/etc/apt/apt-mirrors.txt"; do
  [ -f "$file" ] || continue
  hosts=$(sed -E 's/[[:space:]]+/\n/g' "$file" | sed -nE "s#^$ubuntu_url/?\$#\1#p")
  for host in $hosts; do
    if ! getent hosts "$host" >/dev/null 2>&1; then
      fallback=1
      break 2
    fi
  done
done
[ "$fallback" = 1 ] || exit 0

curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
  --connect-timeout 10 --max-time 30 --output /dev/null \
  "$mirror/dists/$VERSION_CODENAME/InRelease"

for file in "$root"/etc/apt/*.sources "$root"/etc/apt/*.list \
  "$root"/etc/apt/sources.list.d/*.sources "$root"/etc/apt/sources.list.d/*.list \
  "$root/etc/apt/apt-mirrors.txt"; do
  [ -f "$file" ] || continue
  # The sentinel preserves trailing newlines while buffering before tee opens the file.
  before=$(sed -n p "$file"; printf '.')
  after=$(sed -E "
:mirror
s#(^|[[:space:]])$ubuntu_url(/|[[:space:]]|\$)#\1$mirror\5#g
t mirror
" "$file"; printf '.')
  [ "$before" != "$after" ] || continue
  printf '%s' "${after%.}" | sudo tee "$file" >/dev/null
done
printf 'Ubuntu archive DNS unavailable; selected %s with existing apt signature verification\n' "$mirror"
