-- Item 72: staff knowledge assistant ("ถาม AI") over published helpdesk KB articles.
--
-- kb_articles holds the knowledge base. Only published articles become knowledge_chunks (source
-- kind 'kb_article'); unpublishing, archiving, editing or deleting an article drops its chunks
-- through the same trigger the other sources use, and the next ask re-indexes what is published.
-- Who may read an article is private.kb_audience_allows: everyone when every audience list is empty,
-- otherwise matching members. Chunk reads re-check the article under the caller's row security, so
-- retrieval, suggestions and citation fetches only ever see permitted published articles.
-- kb_conversations, kb_messages and kb_message_feedback keep each caller's own Q&A history.
-- Helpdesk tickets are never indexed or touched here.

-- Audience rule. Owners and admins read every article; otherwise an empty audience is everyone and a
-- role in audience_roles admits the member. The security work (item 72 W2) replaces this function
-- with create or replace to add the department and branch lists; keep the signature.
create or replace function private.kb_audience_allows(p_org uuid, p_roles text[], p_department_ids uuid[], p_branch_codes text[])
returns boolean language sql stable security definer set search_path = '' as $$
  select private.is_org_member(p_org) and (
    private.is_org_staff(p_org)
    or (coalesce(cardinality(p_roles), 0) = 0 and coalesce(cardinality(p_department_ids), 0) = 0 and coalesce(cardinality(p_branch_codes), 0) = 0)
    or exists (select 1 from public.memberships m
      where m.org_id = p_org and m.user_id = (select auth.uid()) and m.deactivated_at is null and m.role::text = any(p_roles)));
$$;
revoke all on function private.kb_audience_allows(uuid, text[], uuid[], text[]) from public, anon, service_role;
grant execute on function private.kb_audience_allows(uuid, text[], uuid[], text[]) to authenticated;

create table public.kb_articles (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  title text not null check (length(btrim(title)) between 1 and 200),
  body text not null check (length(btrim(body)) between 1 and 50000),
  category text not null default '' check (length(category) <= 80),
  tags text[] not null default '{}' check (cardinality(tags) <= 20),
  suggested_question text check (suggested_question is null or length(btrim(suggested_question)) between 1 and 200),
  status text not null default 'draft' check (status in ('draft', 'published', 'archived')),
  audience_roles text[] not null default '{}',
  audience_department_ids uuid[] not null default '{}',
  audience_branch_codes text[] not null default '{}',
  created_by uuid default auth.uid() references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id)
);
create index kb_articles_org_status_idx on public.kb_articles(org_id, status, updated_at desc, id);
create index kb_articles_created_by_idx on public.kb_articles(created_by);
create trigger set_updated_at before update on public.kb_articles for each row execute function public.set_updated_at();

alter table public.kb_articles enable row level security;
alter table public.kb_articles force row level security;
revoke all on public.kb_articles from public, anon, authenticated, service_role;
grant select, insert, update, delete on public.kb_articles to authenticated;
-- Staff see drafts to edit them; everyone else sees only published articles meant for them.
create policy kb_articles_read on public.kb_articles for select to authenticated
  using (private.is_org_staff(org_id)
    or (status = 'published' and private.kb_audience_allows(org_id, audience_roles, audience_department_ids, audience_branch_codes)));
create policy kb_articles_insert on public.kb_articles for insert to authenticated with check (private.is_org_staff(org_id));
create policy kb_articles_update on public.kb_articles for update to authenticated
  using (private.is_org_staff(org_id)) with check (private.is_org_staff(org_id));
create policy kb_articles_delete on public.kb_articles for delete to authenticated using (private.is_org_staff(org_id));

create table public.kb_conversations (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null default auth.uid() references auth.users(id) on delete cascade,
  title text not null default '' check (length(title) <= 200),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id)
);
create index kb_conversations_user_idx on public.kb_conversations(user_id, updated_at desc);
create index kb_conversations_org_idx on public.kb_conversations(org_id);
create trigger set_updated_at before update on public.kb_conversations for each row execute function public.set_updated_at();

create table public.kb_messages (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null,
  conversation_id uuid not null,
  user_id uuid not null default auth.uid() references auth.users(id) on delete cascade,
  role text not null check (role in ('user', 'assistant')),
  content text not null check (length(btrim(content)) between 1 and 8000),
  refused boolean not null default false,
  citations jsonb not null default '[]'::jsonb check (jsonb_typeof(citations) = 'array'),
  cited_article_ids uuid[] not null default '{}',
  -- clock_timestamp keeps a question before its answer when both are written in one transaction.
  created_at timestamptz not null default clock_timestamp(),
  unique (org_id, id),
  foreign key (org_id, conversation_id) references public.kb_conversations(org_id, id) on delete cascade
);
create index kb_messages_conversation_idx on public.kb_messages(org_id, conversation_id, created_at);
create index kb_messages_user_idx on public.kb_messages(user_id);

create table public.kb_message_feedback (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null,
  message_id uuid not null,
  user_id uuid not null default auth.uid() references auth.users(id) on delete cascade,
  helpful boolean not null,
  note text check (note is null or length(note) <= 1000),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (message_id, user_id),
  foreign key (org_id, message_id) references public.kb_messages(org_id, id) on delete cascade
);
create index kb_message_feedback_message_idx on public.kb_message_feedback(org_id, message_id);
create index kb_message_feedback_user_idx on public.kb_message_feedback(user_id);
create trigger set_updated_at before update on public.kb_message_feedback for each row execute function public.set_updated_at();

-- History and feedback belong to the member who asked.
alter table public.kb_conversations enable row level security;
alter table public.kb_conversations force row level security;
alter table public.kb_messages enable row level security;
alter table public.kb_messages force row level security;
alter table public.kb_message_feedback enable row level security;
alter table public.kb_message_feedback force row level security;
revoke all on public.kb_conversations, public.kb_messages, public.kb_message_feedback from public, anon, authenticated, service_role;
grant select, insert, update, delete on public.kb_conversations to authenticated;
grant select, insert on public.kb_messages to authenticated;
grant select, insert, update on public.kb_message_feedback to authenticated;
create policy kb_conversations_own on public.kb_conversations for all to authenticated
  using (org_id = any((select private.member_org_ids())::uuid[]) and user_id = (select auth.uid()))
  with check (org_id = any((select private.member_org_ids())::uuid[]) and user_id = (select auth.uid()));
create policy kb_messages_own_read on public.kb_messages for select to authenticated
  using (org_id = any((select private.member_org_ids())::uuid[]) and user_id = (select auth.uid()));
create policy kb_messages_own_insert on public.kb_messages for insert to authenticated
  with check (org_id = any((select private.member_org_ids())::uuid[]) and user_id = (select auth.uid())
    and exists (select 1 from public.kb_conversations c where c.org_id = kb_messages.org_id and c.id = kb_messages.conversation_id and c.user_id = (select auth.uid())));
create policy kb_message_feedback_own on public.kb_message_feedback for all to authenticated
  using (org_id = any((select private.member_org_ids())::uuid[]) and user_id = (select auth.uid()))
  with check (org_id = any((select private.member_org_ids())::uuid[]) and user_id = (select auth.uid())
    and exists (select 1 from public.kb_messages m where m.org_id = kb_message_feedback.org_id and m.id = kb_message_feedback.message_id and m.user_id = (select auth.uid())));

-- The standard restrictive set every assistant table carries.
insert into private.guardrail_table_rules(schema_name, table_name, access_kind, read_modules, write_modules, reason) values
  ('public', 'kb_articles', 'module', '{assistant}', '{assistant}', 'Helpdesk knowledge base; reads also pass the article audience'),
  ('public', 'kb_conversations', 'module', '{assistant}', '{assistant}', 'Own knowledge assistant conversations'),
  ('public', 'kb_messages', 'module', '{assistant}', '{assistant}', 'Own knowledge assistant questions and answers'),
  ('public', 'kb_message_feedback', 'module', '{assistant}', '{assistant}', 'Own feedback on knowledge assistant answers');
do $$
declare t text;
begin
  foreach t in array array['kb_articles', 'kb_conversations', 'kb_messages', 'kb_message_feedback'] loop
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))', t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[]))', t);
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[]))', t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[])) with check (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[]))', t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[]))', t);
    execute format('create policy module_view on public.%I as restrictive for select to authenticated using (org_id = any((select private.module_action_org_ids(''assistant'', ''access''))::uuid[]))', t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[])) with check (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[]))', t);
    execute format('create trigger guard_module_action before insert or update or delete on public.%I for each row execute function private.guard_module_action()', t);
  end loop;
end $$;

-- Published articles join the shared knowledge index as source kind 'kb_article'.
alter table public.knowledge_chunks drop constraint knowledge_chunks_source_kind_check;
alter table public.knowledge_chunks add constraint knowledge_chunks_source_kind_check
  check (source_kind in ('note', 'memory', 'ocr', 'invoice', 'quote', 'purchase_order', 'kb_article'));

create or replace function private.knowledge_source(p_kind text, p_id uuid)
returns table(org_id uuid, module text, title text, href text, body text)
language sql stable security invoker set search_path = '' as $$
  select n.org_id, 'notes', n.title, '/notes/' || n.id, concat_ws(E'\n\n', n.title, nullif(btrim(n.body), ''))
    from public.knowledge_notes n where p_kind = 'note' and n.id = p_id
  union all
  select m.org_id, 'assistant', m.kind, '/assistant/knowledge?memory=' || m.id, m.content
    from public.agent_memories m where p_kind = 'memory' and m.id = p_id and m.agent_id is null
  union all
  select o.org_id, private.module_for_table('ocr_documents', to_jsonb(o)),
    'OCR ' || o.record_type::text || ' p.' || o.page,
    case o.record_type::text when 'expense_claim' then '/expenses/' when 'purchase_order' then '/purchases/' else '/documents/' end || o.record_id,
    concat_ws(E'\n', 'OCR / ผลสแกนเอกสาร',
      (select string_agg(f.key || ': ' || f.value, E'\n' order by f.key) from jsonb_each_text(d.fields) f
        where f.key <> 'lineItems' and f.key !~* '(tax|national|citizen|passport|bank|account|card)' and length(btrim(f.value)) > 0),
      (select string_agg('- ' || (li.value ->> 'description'), E'\n' order by li.n)
         from jsonb_array_elements(case when jsonb_typeof(d.fields -> 'lineItems') = 'array' then d.fields -> 'lineItems' else '[]'::jsonb end) with ordinality li(value, n)
        where length(btrim(coalesce(li.value ->> 'description', ''))) > 0))
    from public.ocr_documents o
    cross join lateral (select case when jsonb_typeof(o.confirmed_fields) = 'object' and o.confirmed_fields <> '{}'::jsonb then o.confirmed_fields else o.original_fields end as fields) d
    where p_kind = 'ocr' and o.id = p_id and jsonb_typeof(d.fields) = 'object'
  union all
  select i.org_id, 'finance', i.number, '/finance/invoices/' || i.id,
    concat_ws(E'\n', 'Invoice / ใบแจ้งหนี้ ' || i.number, nullif(btrim(i.notes), ''), nullif(btrim(i.debit_note_reason), ''),
      (select string_agg('- ' || it.description, E'\n' order by it.position, it.id) from public.invoice_items it
        where it.invoice_id = i.id and length(btrim(it.description)) > 0))
    from public.invoices i where p_kind = 'invoice' and i.id = p_id
  union all
  select q.org_id, 'quotes', q.number, '/quotes/' || q.id,
    concat_ws(E'\n', 'Quotation / ใบเสนอราคา ' || q.number, nullif(btrim(q.notes), ''),
      (select string_agg('- ' || it.description, E'\n' order by it.position, it.id) from public.quote_items it
        where it.quote_id = q.id and length(btrim(it.description)) > 0))
    from public.quotes q where p_kind = 'quote' and q.id = p_id
  union all
  select p.org_id, 'purchases', p.number, '/purchases/' || p.id,
    concat_ws(E'\n', 'Purchase order / ใบสั่งซื้อ ' || p.number, nullif(btrim(p.notes), ''),
      (select string_agg('- ' || it.description, E'\n' order by it.position, it.id) from public.purchase_order_items it
        where it.purchase_order_id = p.id and length(btrim(coalesce(it.description, ''))) > 0))
    from public.purchase_orders p where p_kind = 'purchase_order' and p.id = p_id
  union all
  select a.org_id, 'assistant', a.title, '/kb/articles/' || a.id,
    concat_ws(E'\n\n', a.title, nullif(btrim(a.category), ''), a.body)
    from public.kb_articles a where p_kind = 'kb_article' and a.id = p_id and a.status = 'published';
$$;

create or replace function private.knowledge_source_visible(p_kind text, p_id uuid)
returns boolean language sql stable security invoker set search_path = '' as $$
  select case p_kind
    when 'note' then exists (select 1 from public.knowledge_notes n where n.id = p_id)
    when 'memory' then exists (select 1 from public.agent_memories m where m.id = p_id and m.agent_id is null)
    when 'ocr' then exists (select 1 from public.ocr_documents o where o.id = p_id)
    when 'invoice' then exists (select 1 from public.invoices i where i.id = p_id)
    when 'quote' then exists (select 1 from public.quotes q where q.id = p_id)
    when 'purchase_order' then exists (select 1 from public.purchase_orders p where p.id = p_id)
    when 'kb_article' then exists (select 1 from public.kb_articles a where a.id = p_id and a.status = 'published')
    else false end;
$$;

create trigger knowledge_chunks_stale after update on public.kb_articles for each row
  when (old.title is distinct from new.title or old.body is distinct from new.body
    or old.category is distinct from new.category or old.status is distinct from new.status)
  execute function private.knowledge_drop_source_chunks('kb_article', 'id');
create trigger knowledge_chunks_removed after delete on public.kb_articles for each row
  execute function private.knowledge_drop_source_chunks('kb_article', 'id');

-- p_source_kinds narrows indexing and retrieval to some sources (the assistant asks for kb_article only).
drop function public.knowledge_index_candidates(uuid, integer);
create function public.knowledge_index_candidates(p_org_id uuid, p_limit integer default 20, p_source_kinds text[] default null)
returns table(source_kind text, source_id uuid, source_sha256 text, body text)
language sql stable security invoker set search_path = '' as $$
  with sources as (
    select 'note'::text as kind, n.id, n.updated_at as changed_at from public.knowledge_notes n where n.org_id = p_org_id
    union all select 'memory', m.id, m.updated_at from public.agent_memories m
      where m.org_id = p_org_id and m.agent_id is null and m.user_id = (select auth.uid())
    union all select 'ocr', o.id, o.created_at from public.ocr_documents o where o.org_id = p_org_id
    union all select 'invoice', i.id, i.updated_at from public.invoices i where i.org_id = p_org_id
    union all select 'quote', q.id, q.updated_at from public.quotes q where q.org_id = p_org_id
    union all select 'purchase_order', p.id, p.updated_at from public.purchase_orders p where p.org_id = p_org_id
    union all select 'kb_article', a.id, a.updated_at from public.kb_articles a where a.org_id = p_org_id and a.status = 'published'
  ), pending as (
    select s.kind, s.id, s.changed_at from sources s
    where private.is_org_member(p_org_id)
      and (p_source_kinds is null or s.kind = any(p_source_kinds))
      and not exists (select 1 from public.knowledge_chunks c where c.org_id = p_org_id and c.source_kind = s.kind and c.source_id = s.id)
    order by s.changed_at desc nulls last, s.id
    limit least(greatest(coalesce(p_limit, 20), 1), 50)
  )
  select p.kind, p.id, encode(sha256(convert_to(k.body, 'UTF8')), 'hex'), k.body
  from pending p cross join lateral private.knowledge_source(p.kind, p.id) k
  where k.org_id = p_org_id and length(btrim(coalesce(k.body, ''))) > 0
  order by p.changed_at desc nulls last, p.id;
$$;
revoke all on function public.knowledge_index_candidates(uuid, integer, text[]) from public, anon, service_role;
grant execute on function public.knowledge_index_candidates(uuid, integer, text[]) to authenticated;

drop function public.knowledge_search(uuid, text[], real[], text, integer);
create function public.knowledge_search(p_org_id uuid, p_terms text[], p_embedding real[] default null, p_embedding_model text default null, p_limit integer default 24, p_source_kinds text[] default null)
returns table(leg text, rank integer, score double precision, chunk_id uuid, source_kind text, source_id uuid, module text,
  ordinal smallint, title text, href text, content text, created_at timestamptz)
language plpgsql stable security invoker set search_path = '' as $$
#variable_conflict use_column
declare
  lim integer := least(greatest(coalesce(p_limit, 24), 1), 50);
  terms text[];
  vector_schema text;
begin
  if p_org_id is null or not private.is_org_member(p_org_id) then return; end if;
  -- Terms are folded like the content (NFKC, lower case), so callers need not pre-normalise.
  select coalesce(array_agg(distinct lower(normalize(t.term, nfkc))), '{}') into terms
    from unnest(coalesce(p_terms, '{}'::text[])) with ordinality t(term, n) where t.n <= 24 and char_length(t.term) between 1 and 64;
  if cardinality(terms) > 0 then
    return query
    with visible as (
      select c.id, c.source_kind, c.source_id, c.module, c.ordinal, c.title, c.href, c.content, c.created_at,
        lower(normalize(c.content, nfkc)) as folded
      from public.knowledge_chunks c where c.org_id = p_org_id and (p_source_kinds is null or c.source_kind = any(p_source_kinds))
    ), total as (select count(*)::double precision as n from visible),
    hits as (
      select v.id, t.term,
        ((char_length(v.folded) - char_length(replace(v.folded, t.term, ''))) / char_length(t.term))::double precision as tf
      from visible v cross join unnest(terms) t(term) where strpos(v.folded, t.term) > 0
    ), df as (select h.term, count(*)::double precision as n from hits h group by h.term),
    scored as (
      select h.id, sum(ln(1 + (total.n - df.n + 0.5) / (df.n + 0.5)) * least(h.tf, 10) * 2.2 / (least(h.tf, 10) + 1.2)) as s
      from hits h join df on df.term = h.term cross join total group by h.id
    )
    select 'lexical'::text, (row_number() over (order by s.s desc, v.id))::integer, s.s, v.id, v.source_kind, v.source_id, v.module,
      v.ordinal, v.title, v.href, v.content, v.created_at
    from scored s join visible v on v.id = s.id
    order by s.s desc, v.id limit lim;
  end if;
  if p_embedding is not null and p_embedding_model is not null and cardinality(p_embedding) between 16 and 4096 then
    select n.nspname into vector_schema from pg_catalog.pg_extension e join pg_catalog.pg_namespace n on n.oid = e.extnamespace where e.extname = 'vector';
    if vector_schema is not null then
      return query execute format($q$
        select 'vector'::text, (row_number() over (order by d.distance, d.id))::integer, 1 - d.distance, d.id, d.source_kind, d.source_id, d.module,
          d.ordinal, d.title, d.href, d.content, d.created_at
        from (
          select c.id, c.source_kind, c.source_id, c.module, c.ordinal, c.title, c.href, c.content, c.created_at,
            (c.embedding::%1$I.vector operator(%1$I.<=>) $1::%1$I.vector)::double precision as distance
          from public.knowledge_chunks c
          where c.org_id = $2 and c.embedding_model = $3 and cardinality(c.embedding) = cardinality($1)
            and ($5::text[] is null or c.source_kind = any($5::text[]))
        ) d
        where d.distance = d.distance
        order by d.distance, d.id limit $4 $q$, vector_schema)
      using p_embedding, p_org_id, p_embedding_model, lim, p_source_kinds;
    end if;
  end if;
end $$;
revoke all on function public.knowledge_search(uuid, text[], real[], text, integer, text[]) from public, anon, service_role;
grant execute on function public.knowledge_search(uuid, text[], real[], text, integer, text[]) to authenticated;

-- Suggested questions: permitted published articles, most cited first. It counts citations across the
-- workspace without returning anyone's messages, so it runs as definer and repeats every read gate.
create function public.kb_suggestions(p_org_id uuid, p_limit integer default 6)
returns table(question text, article_id uuid)
language sql stable security definer set search_path = '' as $$
  select coalesce(a.suggested_question, a.title), a.id
  from public.kb_articles a
  where a.org_id = p_org_id and a.status = 'published'
    and (select private.session_assurance_allowed()) and private.workspace_sso_allowed(p_org_id)
    and private.has_module_action(p_org_id, 'assistant', 'access')
    and private.kb_audience_allows(a.org_id, a.audience_roles, a.audience_department_ids, a.audience_branch_codes)
  order by (select count(*) from public.kb_messages m where m.org_id = a.org_id and a.id = any(m.cited_article_ids)) desc,
    a.updated_at desc, a.id
  limit least(greatest(coalesce(p_limit, 6), 1), 20);
$$;
revoke all on function public.kb_suggestions(uuid, integer) from public, anon, service_role;
grant execute on function public.kb_suggestions(uuid, integer) to authenticated;

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.table_name, c.column_name,
  case when c.column_name in ('content', 'note', 'title', 'citations') and c.table_name <> 'kb_articles' then 'personal'
       when c.column_name in ('user_id', 'created_by') then 'personal'
       else 'internal' end,
  case when c.column_name in ('id', 'org_id', 'created_at', 'updated_at') then 'metadata' else 'unverified' end,
  c.column_name not in ('id', 'org_id', 'created_at', 'updated_at')
from information_schema.columns c
where c.table_schema = 'public' and c.table_name in ('kb_articles', 'kb_conversations', 'kb_messages', 'kb_message_feedback')
on conflict do nothing;
