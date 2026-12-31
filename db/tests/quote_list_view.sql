-- The quotes list reads public.quote_list, the quotes with the client's name and the search text (the number, a
-- space and the client name), as a security-invoker view (20261209020000_quote_list_view.sql). An administrator
-- runs this only in an isolated database with all migrations. Fake accounts only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into auth.users(id, email, email_confirmed_at) values
  ('a2000000-0000-4000-8000-000000000001', 'qst-owner@example.invalid', now()),
  ('a2000000-0000-4000-8000-000000000002', 'qst-quoter@example.invalid', now()),
  ('a2000000-0000-4000-8000-000000000003', 'qst-outsider@example.invalid', now());
insert into public.organizations(id, name, slug) values
  ('a2000000-0000-4000-8000-000000000010', 'Synthetic quote search A', 'synthetic-quote-search-a'),
  ('a2000000-0000-4000-8000-000000000020', 'Synthetic quote search B', 'synthetic-quote-search-b');
insert into public.memberships(org_id, user_id, role) values
  ('a2000000-0000-4000-8000-000000000010', 'a2000000-0000-4000-8000-000000000001', 'owner'),
  ('a2000000-0000-4000-8000-000000000010', 'a2000000-0000-4000-8000-000000000002', 'member'),
  ('a2000000-0000-4000-8000-000000000020', 'a2000000-0000-4000-8000-000000000003', 'owner');
insert into public.clients(id, org_id, name) values
  ('a2000000-0000-4000-8000-000000000011', 'a2000000-0000-4000-8000-000000000010', 'Acme Studio'),
  ('a2000000-0000-4000-8000-000000000012', 'a2000000-0000-4000-8000-000000000010', 'ไทย 100% Fresh_Co \ Ltd*'),
  ('a2000000-0000-4000-8000-000000000021', 'a2000000-0000-4000-8000-000000000020', 'Other Org Client');
insert into public.quotes(id, org_id, client_id, number, status, issue_date) values
  ('a2000000-0000-4000-8000-000000000031', 'a2000000-0000-4000-8000-000000000010', 'a2000000-0000-4000-8000-000000000011', 'QST-0001', 'draft', '2026-10-01'),
  ('a2000000-0000-4000-8000-000000000032', 'a2000000-0000-4000-8000-000000000010', 'a2000000-0000-4000-8000-000000000012', 'QST-0002', 'draft', '2026-10-02'),
  ('a2000000-0000-4000-8000-000000000033', 'a2000000-0000-4000-8000-000000000010', 'a2000000-0000-4000-8000-000000000011', 'qst-Mixed-3', 'draft', '2026-10-03'),
  ('a2000000-0000-4000-8000-000000000041', 'a2000000-0000-4000-8000-000000000020', 'a2000000-0000-4000-8000-000000000021', 'QST-OTHER-1', 'draft', '2026-10-01');

-- The old rule of lib/search-facets.ts matchesFacets, as SQL: the lower-cased text `number + " " +
-- client name` contains the lower-cased query. The client's name is read as the caller sees it.
create function pg_temp.old_text(q public.quotes) returns text language sql stable as $$
  select q.number || ' ' || coalesce((select c.name from public.clients c where c.id = q.client_id), '')
$$;
grant execute on function pg_temp.old_text(public.quotes) to authenticated, service_role;

-- The queries the list can receive, a number followed by a client name, mixed case, a space, and every
-- character that is special in LIKE, regular expressions or PostgREST.
create temp table query_terms(term text);
insert into query_terms values
  ('acme'), ('ACME STUDIO'), ('qst-0001 acme'), ('QST-0001 ACME STUDIO'), ('qst-0001 fresh'), ('0001 a'),
  ('qst-mixed-3'), ('QST-MIXED-3 acme'), ('mixed-3 Acme Studio'), ('Q'), ('q'), (' '), ('1 '), ('0002 ไทย'),
  ('100%'), ('%'), ('_'), ('Fresh_Co'), ('Fresh%Co'), ('Fresh.Co'), ('t_'), ('\'), ('\\'), ('Co \ Ltd'), ('Co \\ Ltd'),
  ('*'), ('Ltd*'), ('Ltd.*'), ('.*'), ('^acme'), ('studio$'), ('(acme)'), ('[a-z]'), ('a|b'), ('"'), (',');
grant select on query_terms to authenticated;

-- Shape: a security-invoker view, read-only for the two roles that read quotes, and no more columns than quotes
-- gives the same reader apart from the client's name and the search text.
select is((select c.relkind::text from pg_class c where c.oid = 'public.quote_list'::regclass), 'v', 'quote_list is a view');
select ok(
  (select coalesce('security_invoker=true' = any(c.reloptions), false) from pg_class c where c.oid = 'public.quote_list'::regclass),
  'it runs with the reader''s rights, so their row level security applies');
select is(
  (select string_agg(a.attname, ',' order by a.attname) from pg_attribute a
   where a.attrelid = 'public.quote_list'::regclass and a.attnum > 0 and not a.attisdropped
     and a.attname not in (select q.attname from pg_attribute q where q.attrelid = 'public.quotes'::regclass and q.attnum > 0 and not q.attisdropped)),
  'client_name,search_text', 'the only columns quotes does not have are the client name and the search text');
select is(
  (select string_agg(a.attname, ',' order by a.attname) from pg_attribute a
   where a.attrelid = 'public.quote_list'::regclass and a.attnum > 0 and not a.attisdropped),
  'client_id,client_name,id,issue_date,number,org_id,owner,search_text,status,total_satang,valid_until',
  'the columns are the list''s columns');
select is(
  (select string_agg(format('%s:%s', coalesce(r.rolname, 'PUBLIC'), a.privilege_type), ',' order by coalesce(r.rolname, 'PUBLIC'), a.privilege_type)
   from pg_class c cross join lateral aclexplode(coalesce(c.relacl, acldefault('r', c.relowner))) a
   left join pg_roles r on r.oid = a.grantee
   where c.oid = 'public.quote_list'::regclass and a.grantee <> c.relowner),
  'authenticated:SELECT,service_role:SELECT', 'only authenticated and service_role hold a privilege, and it is select');
select ok(not has_table_privilege('anon', 'public.quote_list', 'select'), 'anon cannot select from it');
select ok(not has_any_column_privilege('anon', 'public.quote_list', 'select'), 'anon holds no column privilege on it either');
select is(
  (select count(*) from pg_roles r cross join unnest(array['INSERT', 'UPDATE', 'DELETE', 'TRUNCATE', 'REFERENCES', 'TRIGGER']) p
   where r.rolname in ('authenticated', 'service_role') and has_table_privilege(r.oid, 'public.quote_list', p)),
  0::bigint, 'authenticated and service_role cannot write to it, and can do nothing to it but select');
select ok(
  (select bool_and(has_table_privilege(r.oid, 'public.quotes', 'select')) from pg_roles r where r.rolname in ('authenticated', 'service_role')),
  'both roles could already select from quotes');

-- A fixture member without the clients area: a custom role holding only quotes.
create function pg_temp.quote_only_role() returns text language sql as $$
  select key from public.roles where name_en = 'Quotes only'
$$;
grant execute on function pg_temp.quote_only_role() to authenticated;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"a2000000-0000-4000-8000-000000000001","aal":"aal1"}', true);
set local role authenticated;
select lives_ok($$select public.save_custom_role('a2000000-0000-4000-8000-000000000010', null, 'Quotes only', 'เฉพาะใบเสนอราคา', array['quotes:access'])$$, 'owner creates a quotes-only role');
select lives_ok($$select public.set_member_roles('a2000000-0000-4000-8000-000000000010', 'a2000000-0000-4000-8000-000000000002', array[pg_temp.quote_only_role()])$$, 'owner gives it to a member');

-- The owner sees every quote and every client name: the same rows as quotes, once each, and the old text.
select is((select count(*) from public.quote_list where org_id = 'a2000000-0000-4000-8000-000000000010'), 3::bigint, 'the owner sees the three quotes');
select is(
  (select count(*) from public.quote_list v join public.quotes q on q.id = v.id), (select count(*) from public.quotes),
  'every quote the owner reads is in the view once, and nothing else is');
select is(
  (select count(*) from public.quote_list v join public.quotes q on q.id = v.id
   where v.search_text is distinct from pg_temp.old_text(q) or v.client_name is distinct from (select c.name from public.clients c where c.id = q.client_id)
      or (v.number, v.status, v.total_satang, v.valid_until, v.issue_date, v.client_id, v.owner, v.org_id) is distinct from (q.number, q.status, q.total_satang, q.valid_until, q.issue_date, q.client_id, q.owner, q.org_id)),
  0::bigint, 'with a visible client the search text is the old text and the columns are the quote''s');
select is(
  (select v.search_text from public.quote_list v where v.id = 'a2000000-0000-4000-8000-000000000031'),
  'QST-0001 Acme Studio', 'the search text is the number, a space and the client name');

-- Every query the list can receive finds the same rows through the database filter (a literal, case
-- insensitive `imatch`) as through the old rule: a number followed by a client name, mixed case, a space,
-- and every character that is special in LIKE, regular expressions or PostgREST.
select is(
  (select count(*) from query_terms t cross join public.quote_list v
   where (v.search_text ~* ('***=' || t.term)) is distinct from (strpos(lower(v.number || ' ' || coalesce((select c.name from public.clients c where c.id = v.client_id), '')), lower(t.term)) > 0)),
  0::bigint, 'the database filter and the old rule agree on every term for every quote');
select is((select count(*) from public.quote_list v where v.search_text ~* '***=qst-0001 acme'), 1::bigint, 'a number followed by a client name finds the quote');
select is((select count(*) from public.quote_list v where v.search_text ~* '***=QST-MIXED-3 ACME'), 1::bigint, 'mixed case finds the quote');
select is((select count(*) from public.quote_list v where v.search_text ~* '***=%'), 1::bigint, 'a percent sign is a character, not a wildcard');
select is((select count(*) from public.quote_list v where v.search_text ~* '***=_'), 1::bigint, 'an underscore finds only the client name that holds one');
select is((select count(*) from public.quote_list v where v.search_text ~* '***=t_'), 0::bigint, 'an underscore is not a one-character wildcard');
select is((select count(*) from public.quote_list v where v.search_text ~* '***=*'), 1::bigint, 'an asterisk is a character, not a wildcard');
select is((select count(*) from public.quote_list v where v.search_text ~* '***=\'), 1::bigint, 'a backslash is a character');

-- A member without the clients area still sees every quote, with an empty client name and no client name in the
-- search text, exactly as the old list showed it.
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"a2000000-0000-4000-8000-000000000002","aal":"aal1"}', true);
select is((select count(*) from public.clients where org_id = 'a2000000-0000-4000-8000-000000000010'), 0::bigint, 'the quotes-only member cannot read clients');
select is((select count(*) from public.quotes where org_id = 'a2000000-0000-4000-8000-000000000010'), 3::bigint, 'the quotes-only member reads the quotes');
select is((select count(*) from public.quote_list where org_id = 'a2000000-0000-4000-8000-000000000010'), 3::bigint, 'and all three are in the list (the client is a left join)');
select is((select count(*) from public.quote_list v where v.client_name is not null), 0::bigint, 'no client name is visible through the view');
select is(
  (select count(*) from public.quote_list v join public.quotes q on q.id = v.id where v.search_text is distinct from (q.number || ' ')),
  0::bigint, 'the search text is the number and a space, as the old text was');
select is((select v.search_text from public.quote_list v where v.id = 'a2000000-0000-4000-8000-000000000031'), 'QST-0001 ', 'the client name is not in it');
select is((select count(*) from public.quote_list v where v.search_text ~* '***=acme'), 0::bigint, 'searching a client name finds nothing without the clients area');
select is((select count(*) from public.quote_list v where v.search_text ~* '***=qst-0001'), 1::bigint, 'searching a number still finds the quote');

-- A member of another organisation gets no row of this organisation and no client name of it.
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"a2000000-0000-4000-8000-000000000003","aal":"aal1"}', true);
select is((select count(*) from public.quote_list where org_id = 'a2000000-0000-4000-8000-000000000010'), 0::bigint, 'the outsider reads no quote of the other organisation through the view');
select is((select count(*) from public.quote_list v where v.id in ('a2000000-0000-4000-8000-000000000031', 'a2000000-0000-4000-8000-000000000032', 'a2000000-0000-4000-8000-000000000033')), 0::bigint, 'not by id either');
select is((select count(*) from public.quote_list v where v.search_text ~* '***=acme' or v.client_name ilike '%acme%'), 0::bigint, 'searching the other organisation''s client name finds nothing');
select is((select count(*) from public.quote_list), (select count(*) from public.quotes), 'the outsider sees exactly the quotes they can read anyway');
select is((select string_agg(v.search_text, ',') from public.quote_list v where v.org_id = 'a2000000-0000-4000-8000-000000000020'), 'QST-OTHER-1 Other Org Client', 'and their own quote, with their own client name');

-- anon is refused, authenticated cannot write through it, service_role reads what the table lets it read.
reset role;
set local role anon;
select throws_ok($$select * from public.quote_list$$, '42501', null, 'anon cannot read the view');
reset role;
set local role authenticated;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"a2000000-0000-4000-8000-000000000001","aal":"aal1"}', true);
select throws_ok($$update public.quote_list set number = 'X' where id = 'a2000000-0000-4000-8000-000000000031'$$, '55000', null, 'authenticated cannot update through the view (it is not updatable, and holds no update privilege)');
select throws_ok($$delete from public.quote_list where id = 'a2000000-0000-4000-8000-000000000031'$$, '55000', null, 'authenticated cannot delete through the view (it is not updatable, and holds no delete privilege)');
reset role;
set local role service_role;
select is((select count(*) from public.quote_list where org_id = 'a2000000-0000-4000-8000-000000000010'), 3::bigint, 'service_role reads the quotes of a workspace through the view');
select is((select count(*) from public.quote_list v where v.search_text is distinct from (select q.number || ' ' || coalesce(c.name, '') from public.quotes q left join public.clients c on c.id = q.client_id where q.id = v.id)), 0::bigint, 'with the old text');
select throws_ok($$insert into public.quote_list(org_id, number) values ('a2000000-0000-4000-8000-000000000010', 'X')$$, '55000', null, 'service_role cannot write through it (not updatable, and no privilege)');
reset role;

select * from finish();
rollback;
