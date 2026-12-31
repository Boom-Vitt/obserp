# Download a pinned release asset. GitHub's anonymous download CDN sometimes answers 503/504 for a long time
# on hosted runners, so after curl's retries fall back to the authenticated API (gh + GH_TOKEN) for github.com
# release URLs. The caller still verifies the pinned SHA-256.
fetch_release() {
  url=$1
  out=$2
  n=0
  while [ "$n" -lt 3 ]; do
    n=$((n + 1))
    if curl -fsSL --retry 5 --retry-all-errors --retry-delay 10 -o "$out" "$url"; then return 0; fi
    if command -v gh >/dev/null 2>&1 && [ -n "${GH_TOKEN:-}" ]; then
      case "$url" in
        https://github.com/*/*/releases/download/*/*)
          rest=${url#https://github.com/}
          repo=${rest%%/releases/download/*}
          tail=${rest#*/releases/download/}
          tag=${tail%%/*}
          file=${tail#*/}
          dir=$(mktemp -d)
          if gh release download "$tag" -R "$repo" -p "$file" -D "$dir" --clobber && [ -s "$dir/$file" ]; then
            mv "$dir/$file" "$out"
            rmdir "$dir" 2>/dev/null || true
            return 0
          fi
          rm -rf "$dir"
          ;;
      esac
    fi
    echo "download of $url failed (attempt $n); waiting" >&2
    sleep $((n * 30))
  done
  return 1
}
