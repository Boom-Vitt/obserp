#!/bin/sh
# Run pgTAP files on this checkout's native test database (pg-stack.sh start) the way
# `supabase test db` did: as postgres, with pg_prove's psql flags under the same TAP harness (core
# Perl's prove), one file at a time, and with pgTAP created in extensions for the run and dropped
# after it when this run created it.
#   pgtap.sh FILE...
set -eu
[ "$#" -gt 0 ] || { echo "usage: pgtap.sh FILE..." >&2; exit 2; }
bin=${ERP_STACK_DIR:-.local-stack}/bin
psql=$bin/psql
[ -x "$psql" ] || { echo "No test database: run pg-stack.sh start first" >&2; exit 1; }
export PGUSER=${PGTAP_USER:-postgres} PGDATABASE=postgres
created=$("$psql" -X -q -A -t -v ON_ERROR_STOP=1 -c "select not exists (select from pg_extension where extname = 'pgtap')")
if [ "$created" = t ]; then "$psql" -X -q -v ON_ERROR_STOP=1 -c 'create extension pgtap with schema extensions'; fi
status=0
# prove splits --exec on whitespace, so resolve the pinned wrapper through PATH.
PATH="$bin:$PATH" prove --exec "psql --no-psqlrc --no-align --quiet --pset pager=off --pset tuples_only=true --set ON_ERROR_STOP=1 --file" "$@" || status=$?
if [ "$created" = t ]; then "$psql" -X -q -v ON_ERROR_STOP=1 -c 'drop extension if exists pgtap'; fi
exit "$status"
