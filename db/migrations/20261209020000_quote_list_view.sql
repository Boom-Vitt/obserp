-- The quotes list is paged in the database, so its search has to run there too. The list used to match the
-- lower-cased text `number || ' ' || client name` against the lower-cased query in memory (lib/search-facets.ts
-- matchesFacets); a query that spans both, such as a number followed by a client name, must still find the quote.
--
-- public.quote_list is the list's read model: the quote columns the list shows, the client's name and that
-- search text, in one relation, so one request pages, counts, filters, searches and groups with no id list.
--
-- Invoker rights (security_invoker), so the reader's row level security decides which quotes and which client
-- names are visible. The client is a left join: a quote whose client the reader may not see (a role with the
-- quotes area but not the clients area) still appears, with an empty client name and a search text that is the
-- number and a space, as the list's `q.clients?.name ?? ""` was.
--
-- Why a view and not a function over the quotes row (`quote_search_text(quotes)` as a PostgREST computed field):
-- the client lookup inside a function re-runs the clients table's policies on every call, about 1.1 ms for every
-- quote scanned (6.3 s for a search over 6,000 quotes); the same join in a view plans those policies once per
-- statement (7 to 11 ms for the page, the count and the group totals).
--
-- Grants: select for the two roles that can already read public.quotes through the platform (authenticated and
-- service_role). anon and PUBLIC get nothing. The columns are a subset of quotes, plus the client's name and the
-- text built from it.
create or replace view public.quote_list with (security_invoker = true) as
select
  q.id,
  q.org_id,
  q.number,
  q.status,
  q.total_satang,
  q.valid_until,
  q.issue_date,
  q.client_id,
  q.owner,
  c.name as client_name,
  q.number || ' ' || coalesce(c.name, '') as search_text
from public.quotes q
left join public.clients c on c.id = q.client_id;

revoke all on public.quote_list from public, anon, authenticated, service_role;
grant select on public.quote_list to authenticated, service_role;
