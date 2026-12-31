create table public.dsr_settings (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  deadline_days integer not null default 30 check(deadline_days between 1 and 365)
);
create table public.dsr_requests (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  request_type text not null check(request_type in ('access','portability','objection','erasure','restriction','rectification','consent_withdrawal')),
  received_on date not null check(isfinite(received_on)),
  channel text not null check(length(btrim(channel)) between 1 and 120),
  subject jsonb not null check(jsonb_typeof(subject)='object'),
  due_on date not null check(isfinite(due_on) and due_on>=received_on),
  status text not null default 'open' check(status in ('open','closed')),
  verification_status text not null default 'pending' check(verification_status in ('pending','verified','failed')),
  verification_method text check(length(btrim(verification_method)) between 1 and 500),
  verified_by uuid references auth.users(id), verified_at timestamptz,
  outcome text check(outcome in ('fulfilled','partly_fulfilled','refused')),
  outcome_reason text check(length(btrim(outcome_reason)) between 1 and 4000),
  closed_at timestamptz, created_by uuid not null references auth.users(id), created_at timestamptz not null default now(),
  erasure_result jsonb,
  unique(org_id,id),
  check((status='closed')=(outcome is not null) and (status='closed')=(closed_at is not null)),
  check(outcome not in ('refused','partly_fulfilled') or outcome_reason is not null),
  check((verification_status='pending')=(verified_by is null) and (verified_by is null)=(verified_at is null))
);
create index dsr_requests_created_by on public.dsr_requests(created_by);
create index dsr_requests_verified_by on public.dsr_requests(verified_by);
create index dsr_requests_deadlines on public.dsr_requests(org_id,due_on) where status='open';
create table public.dsr_events (
  id uuid primary key default gen_random_uuid(), org_id uuid not null,
  request_id uuid not null, action text not null, actor_id uuid not null references auth.users(id),
  detail jsonb not null default '{}', created_at timestamptz not null default now(),
  foreign key(org_id,request_id) references public.dsr_requests(org_id,id) on delete cascade
);
create index dsr_events_actor_id on public.dsr_events(actor_id);
create index dsr_events_request on public.dsr_events(org_id,request_id,created_at,id);
do $$ declare t text; begin
  foreach t in array array['dsr_settings','dsr_requests','dsr_events'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('grant select on public.%I to authenticated',t);
    execute format('create policy dsr_staff_read on public.%I for select to authenticated using(private.is_org_staff(org_id))',t);
  end loop;
end $$;
create policy dsr_audit_trusted on public.audit_log as restrictive for insert to authenticated
  with check(left(entity,4)<>'dsr_');

create function private.dsr_identifier_matches(p_email text,p_phone text,p_name text,p_subject jsonb) returns boolean
language sql immutable set search_path='' as $$
  select (nullif(btrim(p_subject->>'email'),'') is not null and lower(btrim(p_email))=lower(btrim(p_subject->>'email')))
    or (private.telesale_number(p_subject->>'phone') is not null
      and private.telesale_number(p_phone)=private.telesale_number(p_subject->>'phone'))
    or (nullif(p_subject->>'email','') is null and nullif(p_subject->>'phone','') is null and nullif(p_subject->>'userId','') is null
      and lower(btrim(p_name))=lower(btrim(p_subject->>'name')));
$$;
create function private.dsr_phone_pattern(p_subject jsonb) returns text
language sql immutable set search_path='' as $$
  with phone as (select private.telesale_number(p_subject->>'phone') as canonical),
  variants as (
    select substr(canonical,2) as digits from phone where canonical is not null
    union select '0'||substr(canonical,4) from phone where canonical like '+66%'
    union select '00'||substr(canonical,2) from phone where canonical is not null
  )
  select '(^|[^0-9])(?:'||string_agg('\+?'||array_to_string(regexp_split_to_array(digits,''),'[[:space:]().-]*'),'|')||')(?=$|[^0-9])' from variants;
$$;
create function private.dsr_mentions(p_text text,p_subject jsonb) returns boolean
language sql immutable set search_path='' as $$
  select coalesce(p_text ~ private.dsr_phone_pattern(p_subject),false)
    or exists(select 1 from jsonb_each_text(p_subject) where key in ('name','email')
    and length(btrim(value))>=3 and strpos(lower(coalesce(p_text,'')),lower(value))>0);
$$;
create function private.dsr_has_id(p_value text,p_ids jsonb) returns boolean
language sql immutable set search_path='' as $$
  select p_value in(select jsonb_array_elements_text(coalesce(p_ids,'[]')));
$$;
create function private.dsr_redact(p_text text,p_subject jsonb) returns text
language plpgsql immutable set search_path='' as $$
declare token text; remaining text; result text:=p_text; prefix text; at integer;
begin
  if p_text is null then return null; end if;
  if private.dsr_phone_pattern(p_subject) is not null then
    result:=regexp_replace(result,private.dsr_phone_pattern(p_subject),'\1[erased]','g');
  end if;
  for token in select value from jsonb_each_text(p_subject) where key in ('name','email') and length(btrim(value))>=3 loop
    remaining:=result; prefix:=''; at:=strpos(lower(remaining),lower(token));
    while at>0 loop
      prefix:=prefix||left(remaining,at-1)||'[erased]'; remaining:=substr(remaining,at+length(token));
      at:=strpos(lower(remaining),lower(token));
    end loop;
    result:=prefix||remaining;
  end loop;
  return result;
end $$;
create function private.dsr_redact_json(p_value jsonb,p_subject jsonb) returns jsonb
language plpgsql immutable set search_path='' as $$
declare result jsonb;
begin
  case jsonb_typeof(p_value)
    when 'string' then return to_jsonb(private.dsr_redact(p_value#>>'{}',p_subject));
    when 'array' then select coalesce(jsonb_agg(private.dsr_redact_json(value,p_subject)),'[]') into result from jsonb_array_elements(p_value);
    when 'object' then select coalesce(jsonb_object_agg(key,private.dsr_redact_json(value,p_subject)),'{}') into result from jsonb_each(p_value);
    else return p_value;
  end case;
  return result;
end $$;

create function private.dsr_scope(p_org uuid,p_subject jsonb) returns jsonb
language plpgsql stable set search_path='' as $$
declare scope jsonb:='{}'; ids jsonb;
begin
  select coalesce(jsonb_agg(id),'[]') into ids from public.contacts where org_id=p_org
    and private.dsr_identifier_matches(email,phone,name,p_subject);
  scope:=jsonb_build_object('contacts',ids);
  select coalesce(jsonb_agg(distinct client_id),'[]') into ids from public.contacts where org_id=p_org and private.dsr_has_id(id::text,scope->'contacts');
  scope:=scope||jsonb_build_object('clients',ids);
  select coalesce(jsonb_agg(id),'[]') into ids from public.deals where org_id=p_org and private.dsr_has_id(client_id::text,scope->'clients');
  scope:=scope||jsonb_build_object('deals',ids);
  select coalesce(jsonb_agg(id),'[]') into ids from public.quotes where org_id=p_org and
    (private.dsr_has_id(client_id::text,scope->'clients') or private.dsr_identifier_matches(to_jsonb(quotes)->>'accepted_by_email',null,null,p_subject));
  scope:=scope||jsonb_build_object('quotes',ids);
  select coalesce(jsonb_agg(id),'[]') into ids from public.invoices where org_id=p_org and private.dsr_has_id(client_id::text,scope->'clients');
  scope:=scope||jsonb_build_object('invoices',ids);
  select coalesce(jsonb_agg(id),'[]') into ids from public.vendors where org_id=p_org and private.dsr_identifier_matches(email,phone,name,p_subject);
  scope:=scope||jsonb_build_object('vendors',ids);
  select coalesce(jsonb_agg(m.user_id),'[]') into ids from public.memberships m join auth.users u on u.id=m.user_id
    where m.org_id=p_org and (m.user_id::text=p_subject->>'userId' or private.dsr_identifier_matches(u.email,u.phone,null,p_subject));
  scope:=scope||jsonb_build_object('users',ids);
  select coalesce(jsonb_agg(id),'[]') into ids from public.expense_claims where org_id=p_org and private.dsr_has_id(employee::text,scope->'users');
  scope:=scope||jsonb_build_object('expense_claims',ids);
  select coalesce(jsonb_agg(t.id),'[]') into ids from public.inbox_threads t where t.org_id=p_org and
    (private.dsr_has_id(t.contact_id::text,scope->'contacts') or exists(select 1 from public.inbox_identities i where i.org_id=p_org and i.thread_id=t.id and private.dsr_identifier_matches(i.email,i.phone,i.display_name,p_subject)));
  scope:=scope||jsonb_build_object('threads',ids);
  select coalesce(jsonb_agg(id),'[]') into ids from public.inbox_identities where org_id=p_org and private.dsr_has_id(thread_id::text,scope->'threads');
  scope:=scope||jsonb_build_object('identities',ids);
  select coalesce(jsonb_agg(id),'[]') into ids from public.telesale_calls where org_id=p_org and
    (private.dsr_has_id(contact_id::text,scope->'contacts') or private.dsr_has_id(agent_id::text,scope->'users') or private.dsr_identifier_matches(null,number,null,p_subject));
  return scope||jsonb_build_object('calls',ids,'records',coalesce(scope->'clients','[]')||coalesce(scope->'deals','[]')||coalesce(scope->'quotes','[]')||coalesce(scope->'invoices','[]')||coalesce(scope->'vendors','[]')||coalesce(scope->'expense_claims','[]'));
end $$;

create function private.dsr_collect(p_org uuid,p_subject jsonb,p_crm boolean) returns jsonb
language plpgsql stable set search_path='' as $$
declare scope jsonb:=private.dsr_scope(p_org,p_subject); rule record; rows jsonb; result jsonb:='{}';
begin
  for rule in select * from (values
    ('contacts',true,'private.dsr_has_id(j->>''id'',$3->''contacts'')'),
    ('clients',true,'private.dsr_has_id(j->>''id'',$3->''clients'')'),
    ('deals',true,'private.dsr_has_id(j->>''id'',$3->''deals'')'),
    ('activities',true,'private.dsr_has_id(j->>''client_id'',$3->''clients'') or private.dsr_mentions(j->>''body'',$2)'),
    ('lead_submissions',true,'private.dsr_has_id(j->>''client_id'',$3->''clients'')'),
    ('inbox_threads',true,'private.dsr_has_id(j->>''id'',$3->''threads'')'),
    ('inbox_identities',true,'private.dsr_has_id(j->>''id'',$3->''identities'')'),
    ('inbox_messages',true,'private.dsr_has_id(j->>''identity_id'',$3->''identities'') or private.dsr_mentions(j->>''body'',$2)'),
    ('inbox_notes',true,'private.dsr_has_id(j->>''thread_id'',$3->''threads'') or private.dsr_mentions(j->>''body'',$2)'),
    ('quotes',false,'private.dsr_has_id(j->>''id'',$3->''quotes'')'),
    ('quote_items',false,'private.dsr_has_id(j->>''quote_id'',$3->''quotes'')'),
    ('invoices',false,'private.dsr_has_id(j->>''id'',$3->''invoices'')'),
    ('invoice_items',false,'private.dsr_has_id(j->>''invoice_id'',$3->''invoices'')'),
    ('invoice_snapshots',false,'private.dsr_has_id(j->>''invoice_id'',$3->''invoices'')'),
    ('vendors',false,'private.dsr_has_id(j->>''id'',$3->''vendors'')'),
    ('time_entries',false,'private.dsr_has_id(j->>''user_id'',$3->''users'') or private.dsr_mentions(j->>''notes'',$2)'),
    ('expense_claims',false,'private.dsr_has_id(j->>''id'',$3->''expense_claims'')'),
    ('expense_lines',false,'private.dsr_has_id(j->>''claim_id'',$3->''expense_claims'')'),
    ('record_notes',false,'private.dsr_has_id(j->>''record_id'',$3->''records'') or private.dsr_mentions(j->>''body'',$2)'),
    ('record_attachments',false,'private.dsr_has_id(j->>''record_id'',$3->''records'') or private.dsr_has_id(j->>''uploaded_by'',$3->''users'') or private.dsr_mentions(j->>''filename'',$2)'),
    ('ocr_documents',false,'private.dsr_has_id(j->>''record_id'',$3->''records'') or private.dsr_mentions((j->''original_fields'')::text,$2) or private.dsr_mentions((j->''confirmed_fields'')::text,$2)'),
    ('agent_conversations',false,'private.dsr_has_id(j->>''user_id'',$3->''users'') or private.dsr_mentions((j->''messages'')::text,$2)'),
    ('agent_ocr_results',false,'private.dsr_has_id(j->>''user_id'',$3->''users'') or private.dsr_mentions((j->''result'')::text,$2)'),
    ('agent_memory_proposals',false,'private.dsr_has_id(j->>''user_id'',$3->''users'') or private.dsr_mentions(j->>''content'',$2)'),
    ('agent_memories',false,'private.dsr_has_id(j->>''user_id'',$3->''users'') or private.dsr_mentions(j->>''content'',$2)'),
    ('telesale_calls',false,'private.dsr_has_id(j->>''id'',$3->''calls'')'),
    ('telesale_recordings',false,'private.dsr_has_id(j->>''call_id'',$3->''calls'')')
  ) r(table_name,crm,predicate) where crm=p_crm loop
    execute format('select coalesce(jsonb_agg(j-array[''path'',''portal_token'']),''[]'') from (select to_jsonb(t) j from public.%I t where org_id=$1) source where %s',rule.table_name,rule.predicate)
      into rows using p_org,p_subject,scope;
    if jsonb_array_length(rows)>10000 then raise exception 'DSR module exceeds export limit' using errcode='22023'; end if;
    result:=result||jsonb_build_object(rule.table_name,rows);
  end loop;
  if not p_crm then
    select coalesce(jsonb_agg(jsonb_build_object('user_id',m.user_id,'role',m.role,'full_name',p.full_name,'avatar_url',p.avatar_url)),'[]') into rows
      from public.memberships m left join public.profiles p on p.id=m.user_id where m.org_id=p_org and private.dsr_has_id(m.user_id::text,scope->'users');
    result:=result||jsonb_build_object('team_members',rows);
  end if;
  return result;
end $$;

create function private.crm_person_export(p_org uuid,p_subject jsonb) returns jsonb
language sql stable set search_path='' as $$ select private.dsr_collect(p_org,p_subject,true); $$;

create function private.crm_person_erase(p_org uuid,p_subject jsonb,p_records jsonb) returns jsonb
language plpgsql set search_path='' as $$
declare result jsonb:='[]'; changed integer;
begin
  update public.contacts set name='Erased subject',email=null,phone=null,role=null,do_not_call=true
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'contacts'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','contacts','action','anonymised','count',changed));
  update public.deals set notes=private.dsr_redact(notes,p_subject),title=private.dsr_redact(title,p_subject)
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'deals'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','deals','action','anonymised','count',changed));
  update public.activities set body=private.dsr_redact(body,p_subject) where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'activities'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','activities','action','anonymised','count',changed));
  delete from public.lead_submissions where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'lead_submissions'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','lead_submissions','action','erased','count',changed));
  update public.inbox_messages set body=private.dsr_redact(body,p_subject)
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'inbox_messages'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','inbox_messages','action','anonymised','count',changed));
  update public.inbox_notes set body=private.dsr_redact(body,p_subject)
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'inbox_notes'));
  update public.inbox_threads set title=private.dsr_redact(title,p_subject),tags='{}'
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'inbox_threads'));
  update public.inbox_identities set display_name='Erased subject',email=null,phone=null
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'inbox_identities'))
      and private.dsr_identifier_matches(email,phone,display_name,p_subject);
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','inbox_identities','action','anonymised','count',changed));
  result:=result||jsonb_build_array(jsonb_build_object('module','clients','action','kept','count',jsonb_array_length(p_records->'clients'),'reason','Shared customer and financial records require review; linked contacts were anonymised.'));
  return result;
end $$;

create function private.dsr_erase(p_org uuid,p_subject jsonb,p_records jsonb) returns jsonb
language plpgsql set search_path='' as $$
declare result jsonb:=private.crm_person_erase(p_org,p_subject,p_records); changed integer; key text; pending jsonb:='[]'; scope jsonb:=private.dsr_scope(p_org,p_subject);
begin
  update public.vendors set email=null,phone=null,notes=private.dsr_redact(notes,p_subject),
    name=case when lower(name)=lower(p_subject->>'name') then 'Erased subject' else name end
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'vendors'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','vendors','action','anonymised','count',changed,'reason','Contact fields removed; financial identity fields retained for accounting review.'));
  update public.record_notes set body=private.dsr_redact(body,p_subject) where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'record_notes'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','record_notes','action','anonymised','count',changed));
  delete from public.time_entries where org_id=p_org and invoice_id is null and private.dsr_has_id(user_id::text,scope->'users')
    and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'time_entries'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','time_entries','action','erased','count',changed),jsonb_build_object('module','time_entries','action','kept','count',jsonb_array_length(p_records->'time_entries')-changed,'reason','Billed time and entries belonging to other people require financial retention review.'));
  foreach key in array array['agent_memory_proposals','agent_memories','agent_ocr_results','agent_conversations'] loop
    execute format('delete from public.%I where org_id=$1 and private.dsr_has_id(user_id::text,$2->''users'') and id in(select (value->>''id'')::uuid from jsonb_array_elements($3))',key)
      using p_org,scope,p_records->key;
    get diagnostics changed=row_count;
    result:=result||jsonb_build_array(jsonb_build_object('module',key,'action','erased','count',changed));
  end loop;
  update public.agent_conversations set title=private.dsr_redact(title,p_subject),messages=private.dsr_redact_json(messages,p_subject)
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'agent_conversations'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','agent_conversations','action','redacted','count',changed));
  update public.agent_ocr_results set result=private.dsr_redact_json(agent_ocr_results.result,p_subject)
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'agent_ocr_results'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','agent_ocr_results','action','redacted','count',changed));
  foreach key in array array['agent_memory_proposals','agent_memories'] loop
    execute format('update public.%I set content=private.dsr_redact(content,$2) where org_id=$1 and id in(select (value->>''id'')::uuid from jsonb_array_elements($3))',key) using p_org,p_subject,p_records->key;
    get diagnostics changed=row_count;
    result:=result||jsonb_build_array(jsonb_build_object('module',key,'action','redacted','count',changed));
  end loop;
  update public.telesale_calls set notes=private.dsr_redact(notes,p_subject) where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'telesale_calls'));
  foreach key in array array['quotes','quote_items','invoices','invoice_items','invoice_snapshots','expense_claims','expense_lines','ocr_documents','team_members','telesale_calls','record_attachments','telesale_recordings'] loop
    result:=result||jsonb_build_array(jsonb_build_object('module',key,'action','kept','count',jsonb_array_length(p_records->key),'reason',case
      when key in ('record_attachments','telesale_recordings') then 'Only attributable subject-owned files are eligible for cleanup; shared files require manual retention review and metadata remains until cleanup succeeds.'
      when key='team_members' then 'Global identity and memberships require a separate account review; other workspaces must not be changed.'
      when key='telesale_calls' then 'Immutable call provenance is retained; free-text notes were anonymised.'
      else 'Financial and accounting evidence retained for operator retention review; issued invoices and snapshots are immutable.' end));
  end loop;
  select coalesce(jsonb_agg(jsonb_build_object('kind','attachment','id',value->>'id')),'[]') into pending from jsonb_array_elements(p_records->'record_attachments')
    where value->>'record_type' in ('client','deal') and private.dsr_has_id(value->>'uploaded_by',scope->'users') and not exists(select 1 from public.ocr_documents where org_id=p_org and (attachment_id=(value->>'id')::uuid or raster_attachment_id=(value->>'id')::uuid));
  select pending||coalesce(jsonb_agg(jsonb_build_object('kind','recording','id',value->>'id')),'[]') into pending from jsonb_array_elements(p_records->'telesale_recordings');
  return jsonb_build_object('modules',result,'pendingFiles',pending);
end $$;

create function public.dsr_command(p_org uuid,p_command text,p_data jsonb default '{}') returns jsonb
language plpgsql security definer set search_path='' as $$
declare item public.dsr_requests; result jsonb; records jsonb; deadline integer; event_detail jsonb:='{}'; subject_value jsonb; allowed text[];
  today date:=timezone('Asia/Bangkok',now())::date; attachment public.record_attachments; cleanup_id uuid; cleanup_kind text;
begin
  if not private.is_org_staff(p_org) then raise exception 'DSR access denied' using errcode='42501'; end if;
  if p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>16000 then raise exception 'Invalid DSR command' using errcode='22023'; end if;
  allowed:=case p_command when 'create' then array['type','receivedOn','channel','subject'] when 'settings' then array['deadlineDays']
    when 'verify' then array['id','method','status'] when 'close' then array['id','outcome','reason']
    when 'find' then array['id'] when 'export' then array['id'] when 'erase' then array['id','confirmed']
    when 'recording_erased' then array['id','recordingId'] when 'attachment_cleanup' then array['id','attachmentId']
    when 'attachment_erased' then array['id','attachmentId'] else array[]::text[] end;
  if exists(select 1 from jsonb_object_keys(p_data) k where not(k=any(allowed))) then raise exception 'Unknown DSR field' using errcode='22023'; end if;
  select coalesce((select deadline_days from public.dsr_settings where org_id=p_org),30) into deadline;
  if p_command='list' then
    select coalesce(jsonb_agg(to_jsonb(r)||jsonb_build_object('history',coalesce((select jsonb_agg(to_jsonb(e) order by e.created_at,e.id) from public.dsr_events e where e.org_id=p_org and e.request_id=r.id),'[]')) order by r.due_on,r.id),'[]') into result
      from public.dsr_requests r where r.org_id=p_org;
    return jsonb_build_object('requests',result,'deadlineDays',deadline);
  elsif p_command='deadlines' then
    return (select jsonb_build_object('overdue',count(*) filter(where due_on<today),'dueSoon',count(*) filter(where due_on>=today and due_on<=today+7)) from public.dsr_requests where org_id=p_org and status='open');
  elsif p_command='refused_requests' then
    select coalesce(jsonb_agg(jsonb_build_object('id',id,'type',request_type,'receivedOn',received_on,'outcome',outcome,'reason',outcome_reason,'closedAt',closed_at) order by closed_at),'[]') into result from public.dsr_requests where org_id=p_org and outcome in ('refused','partly_fulfilled');
  elsif p_command='settings' then
    if (p_data->>'deadlineDays') is null or (p_data->>'deadlineDays')::integer not between 1 and 365 then raise exception 'Invalid deadline' using errcode='22023'; end if;
    insert into public.dsr_settings(org_id,deadline_days) values(p_org,(p_data->>'deadlineDays')::integer) on conflict(org_id) do update set deadline_days=excluded.deadline_days;
    result:=jsonb_build_object('deadlineDays',p_data->'deadlineDays');
  elsif p_command='create' then
    subject_value:=p_data->'subject';
    if jsonb_typeof(subject_value) is distinct from 'object' or jsonb_typeof(subject_value->'name') is distinct from 'string'
      or coalesce(length(btrim(subject_value->>'name')),0) not between 1 and 200
      or exists(select 1 from jsonb_object_keys(subject_value) k where k not in ('name','email','phone','userId'))
      or exists(select 1 from jsonb_each(subject_value) where jsonb_typeof(value)<>'string')
      or coalesce(length(btrim(p_data->>'channel')),0) not between 1 and 120
      or p_data->>'type' is null or p_data->>'type' not in ('access','portability','objection','erasure','restriction','rectification','consent_withdrawal')
      or p_data->>'receivedOn' is null or p_data->>'receivedOn' !~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$'
      or length(coalesce(subject_value->>'email',''))>320 or length(coalesce(subject_value->>'phone',''))>80
      or (subject_value ? 'email' and (subject_value->>'email') !~ '^[^[:space:]@]+@[^[:space:]@]+\.[^[:space:]@]+$')
      or (subject_value ? 'phone' and private.telesale_number(subject_value->>'phone') is null) then raise exception 'Invalid DSR intake' using errcode='22023'; end if;
    if subject_value ? 'userId' and not exists(select 1 from public.memberships where org_id=p_org and user_id=(subject_value->>'userId')::uuid) then raise exception 'Subject is not a workspace member' using errcode='22023'; end if;
    if subject_value ? 'userId' then subject_value:=jsonb_set(subject_value,'{userId}',to_jsonb(((subject_value->>'userId')::uuid)::text)); end if;
    insert into public.dsr_requests(org_id,request_type,received_on,channel,subject,due_on,created_by)
      values(p_org,p_data->>'type',(p_data->>'receivedOn')::date,btrim(p_data->>'channel'),subject_value,(p_data->>'receivedOn')::date+deadline,auth.uid()) returning * into item;
    result:=to_jsonb(item); event_detail:=jsonb_build_object('type',item.request_type,'dueOn',item.due_on);
  elsif p_command in ('verify','find','export','erase','close','recording_erased','attachment_cleanup','attachment_erased') then
    select * into item from public.dsr_requests where org_id=p_org and id=(p_data->>'id')::uuid for update;
    if item.id is null then raise exception 'DSR request unavailable' using errcode='P0002'; end if;
    if p_command in ('verify','erase','close') and item.status='closed' then raise exception 'DSR request is closed' using errcode='22023'; end if;
    case p_command
    when 'verify' then
      if p_data->>'status' is null or p_data->>'status' not in ('verified','failed') or coalesce(length(btrim(p_data->>'method')),0) not between 1 and 500 then raise exception 'Identity verification method required' using errcode='22023'; end if;
      update public.dsr_requests set verification_status=p_data->>'status',verification_method=btrim(p_data->>'method'),verified_by=auth.uid(),verified_at=now() where id=item.id returning * into item;
      result:=to_jsonb(item); event_detail:=jsonb_build_object('status',item.verification_status,'method',item.verification_method);
    when 'close' then
      if p_data->>'outcome' is null or p_data->>'outcome' not in ('fulfilled','partly_fulfilled','refused')
        or length(coalesce(p_data->>'reason',''))>4000 or (p_data->>'outcome' in ('partly_fulfilled','refused') and coalesce(length(btrim(p_data->>'reason')),0)=0)
        or (p_data->>'outcome'<>'refused' and item.verification_status<>'verified') then raise exception 'A verified subject and outcome reason are required' using errcode='22023'; end if;
      update public.dsr_requests set status='closed',outcome=p_data->>'outcome',outcome_reason=nullif(btrim(p_data->>'reason'),''),closed_at=now() where id=item.id returning * into item;
      result:=to_jsonb(item); event_detail:=jsonb_build_object('outcome',item.outcome,'reason',item.outcome_reason);
    when 'recording_erased','attachment_cleanup','attachment_erased' then
      cleanup_kind:=case when p_command='recording_erased' then 'recording' else 'attachment' end;
      cleanup_id:=(p_data->>(cleanup_kind||'Id'))::uuid;
      if item.verification_status<>'verified' or item.request_type<>'erasure' or item.erasure_result is null or cleanup_id is null
        or not exists(select 1 from jsonb_array_elements(item.erasure_result->'pendingFiles') where value->>'kind'=cleanup_kind and value->>'id'=cleanup_id::text)
        then raise exception 'File cleanup is not authorized' using errcode='22023'; end if;
      if cleanup_kind='attachment' then
        select * into attachment from public.record_attachments where org_id=p_org and id=cleanup_id for update;
        if attachment.id is null or attachment.record_type::text not in ('client','deal')
          or exists(select 1 from public.ocr_documents where org_id=p_org and (attachment_id=cleanup_id or raster_attachment_id=cleanup_id)) then raise exception 'Attachment requires retention review' using errcode='22023'; end if;
        if p_command='attachment_erased' then
          if not exists(select 1 from public.dsr_events where org_id=p_org and request_id=item.id and action='attachment_cleanup' and detail->>'attachmentId'=cleanup_id::text)
            or exists(select 1 from storage.objects where bucket_id='record-attachments' and name=attachment.path) then raise exception 'Attachment cleanup is not confirmed' using errcode='22023'; end if;
          delete from public.record_attachments where org_id=p_org and id=cleanup_id;
        end if;
      elsif exists(select 1 from public.telesale_recordings where org_id=p_org and id=cleanup_id) then raise exception 'Recording cleanup is not confirmed' using errcode='22023';
      end if;
      if p_command='attachment_cleanup' then result:=to_jsonb(attachment);
      else
        select jsonb_set(item.erasure_result,'{pendingFiles}',coalesce(jsonb_agg(value) filter(where value->>'kind'<>cleanup_kind or value->>'id'<>cleanup_id::text),'[]')) into result from jsonb_array_elements(item.erasure_result->'pendingFiles');
        select jsonb_set(result,'{modules}',jsonb_agg(case when value->>'module'=case when cleanup_kind='recording' then 'telesale_recordings' else 'record_attachments' end and value->>'action'='kept' then jsonb_set(value,'{count}',to_jsonb(greatest(0,(value->>'count')::integer-1))) else value end)) into result from jsonb_array_elements(result->'modules');
        result:=jsonb_set(result,'{modules}',(result->'modules')||jsonb_build_array(jsonb_build_object('module',case when cleanup_kind='recording' then 'telesale_recordings' else 'record_attachments' end,'action','erased','count',1)));
        update public.dsr_requests set erasure_result=result where id=item.id;
      end if;
      event_detail:=jsonb_build_object(cleanup_kind||'Id',cleanup_id);
    else
      if item.verification_status<>'verified' then raise exception 'Verified identity is required' using errcode='42501'; end if;
      if p_command in ('export','erase') and (item.verification_status<>'verified' or
        (nullif(item.subject->>'email','') is null and nullif(item.subject->>'phone','') is null and nullif(item.subject->>'userId','') is null)) then raise exception 'Verified identity and a stable identifier are required' using errcode='42501'; end if;
      if p_command='export' and item.request_type not in ('access','portability') then raise exception 'Request does not permit export' using errcode='22023'; end if;
      if p_command='erase' and (item.request_type<>'erasure' or p_data->'confirmed' is distinct from 'true'::jsonb) then raise exception 'An erasure request and explicit confirmation are required' using errcode='22023'; end if;
      if p_command='erase' and item.erasure_result is not null then result:=item.erasure_result;
      else
        records:=private.crm_person_export(p_org,item.subject)||private.dsr_collect(p_org,item.subject,false);
        if p_command='erase' then
          result:=private.dsr_erase(p_org,item.subject,records);
          update public.dsr_requests set erasure_result=result where id=item.id;
        else result:=jsonb_build_object('requestId',item.id,'generatedAt',now(),'reviewRequired',true,'modules',records);
        end if;
      end if;
      event_detail:=case when p_command='erase' then result else jsonb_build_object('reviewRequired',true) end;
    end case;
  else raise exception 'Unknown DSR command' using errcode='22023';
  end if;
  if item.id is not null then insert into public.dsr_events(org_id,request_id,action,actor_id,detail) values(p_org,item.id,p_command,auth.uid(),event_detail); end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta) values(p_org,auth.uid(),'dsr_request',item.id,p_command,'Data subject request action',event_detail);
  return result;
exception when invalid_text_representation or invalid_datetime_format or datetime_field_overflow or numeric_value_out_of_range then
  raise exception 'Invalid DSR command value' using errcode='22023';
end $$;
revoke all on function public.dsr_command(uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.dsr_command(uuid,text,jsonb) to authenticated;
create function private.can_delete_dsr_attachment(p_path text) returns boolean
language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.record_attachments a join public.dsr_requests r on r.org_id=a.org_id
    where a.path=p_path and a.record_type::text in ('client','deal') and private.is_org_staff(a.org_id)
      and r.request_type='erasure' and r.verification_status='verified'
      and exists(select 1 from jsonb_array_elements(r.erasure_result->'pendingFiles') where value->>'kind'='attachment' and value->>'id'=a.id::text)
      and exists(select 1 from public.dsr_events e where e.org_id=r.org_id and e.request_id=r.id and e.action='attachment_cleanup' and e.detail->>'attachmentId'=a.id::text)
      and not exists(select 1 from public.ocr_documents o where o.org_id=a.org_id and (o.attachment_id=a.id or o.raster_attachment_id=a.id)));
$$;
revoke all on function private.can_delete_dsr_attachment(text) from public,anon,service_role;
grant execute on function private.can_delete_dsr_attachment(text) to authenticated;
create policy dsr_prepared_attachment_cleanup on storage.objects for delete to authenticated
  using(bucket_id='record-attachments' and private.can_delete_dsr_attachment(name));
do $$ declare f record; begin
  for f in select p.oid::regprocedure signature from pg_proc p join pg_namespace n on n.oid=p.pronamespace where n.nspname='private' and (p.proname like 'dsr_%' or p.proname in ('crm_person_export','crm_person_erase')) loop
    execute format('revoke all on function %s from public,anon,authenticated,service_role',f.signature);
  end loop;
end $$;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true from pg_class c join pg_namespace n on n.oid=c.relnamespace
  join pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
  where n.nspname='public' and c.relname in ('dsr_settings','dsr_requests','dsr_events');
