#!/bin/sh
set -eu
export NODE_OPTIONS="${NODE_OPTIONS:---max-old-space-size=4096}"
export BBN_EDITION="${BBN_EDITION:-community}"
unset LD_LIBRARY_PATH
corepack pnpm@10.33.4 --dir ui install --frozen-lockfile --ignore-scripts
corepack pnpm@10.33.4 --dir ui build
test -s obserp/internal/kernel/uidist/index.html
mkdir -p dist
tar -C obserp/internal/kernel -cf dist/erp-standalone.tar uidist
