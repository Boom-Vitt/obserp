-- A worker that entered the old function before 100514 committed can
-- finish late. Run this file in a new transaction after that commit.
-- Fail closed instead of cancelling a session or silently marking a partial
-- upgrade complete. See docs/database/environments.md for restart steps.
do $$
begin
  if current_setting('transaction_isolation') <> 'read committed'
     or to_regclass('private.kb_index_fences') is null
     or exists (
       select 1 from pg_catalog.pg_locks
       where pid = pg_backend_pid() and relation = 'private.kb_index_fences'::regclass
         and mode = 'AccessExclusiveLock' and granted
     ) then
    raise exception 'Commit KB index protection before cleanup' using errcode = '55006';
  end if;

  -- Virtual transaction locks include readers and idle-in-transaction
  -- clients regardless of login/SET ROLE. No query text, session state or
  -- timestamp visibility is required. An ordinary idle connection is safe.
  if exists (
    select 1 from pg_catalog.pg_locks l
    join pg_catalog.pg_stat_activity a on a.pid = l.pid
    where l.locktype = 'virtualxid' and l.mode = 'ExclusiveLock' and l.granted
      and l.pid <> pg_backend_pid() and a.datname = current_database()
      and a.backend_type is distinct from 'autovacuum worker'
  ) or exists (
    select 1 from pg_catalog.pg_prepared_xacts where database = current_database()
  ) then
    raise exception 'Close the app and finish outstanding database transactions before retrying'
      using errcode = '55006';
  end if;
end $$;

-- This statement takes a fresh snapshot after the drain check.
-- Before the lock, invalidation could finish just before a stale insert.
-- Discard only those derived KB rows whose published source is gone or
-- changed. Use the exact text definition used by kb_index_pending.
delete from public.knowledge_chunks c
where c.source_kind = 'kb_article'
  and not exists (
    select 1 from private.knowledge_source('kb_article', c.source_id) s
    where s.org_id = c.org_id
      and encode(sha256(convert_to(s.body, 'UTF8')), 'hex') = c.source_sha256
  );
