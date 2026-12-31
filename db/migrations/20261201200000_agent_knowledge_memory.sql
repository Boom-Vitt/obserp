alter table public.agent_memories
  add column agent_id uuid,
  add column source_conversation_id uuid,
  add column kind text not null default 'preference' check (kind in ('fact','preference','decision')),
  add column confidence numeric not null default 1 check (confidence between 0 and 1),
  add column revision integer not null default 0 check (revision >= 0),
  add column updated_at timestamptz not null default now();

update public.agent_memories m set agent_id=c.agent_id, source_conversation_id=c.id
from public.agent_memory_proposals p join public.agent_conversations c on c.id=p.conversation_id
where m.id=p.id and m.org_id=p.org_id and m.user_id=p.user_id;

alter table public.agent_memories
  add constraint agent_memory_definition_owner foreign key (agent_id,org_id,user_id)
    references public.agent_definitions(id,org_id,user_id) on delete cascade,
  add constraint agent_memory_source_owner foreign key (source_conversation_id,org_id,user_id)
    references public.agent_conversations(id,org_id,user_id) on delete set null (source_conversation_id);
create index agent_memory_definition_owner_idx on public.agent_memories(agent_id,org_id,user_id);
create index agent_memory_source_owner_idx on public.agent_memories(source_conversation_id,org_id,user_id);

create function private.validate_agent_memory_content()
returns trigger language plpgsql set search_path = '' as $$
begin
  if new.content ~* '(api[_ -]?key|password|secret|token|cookie|รหัสผ่าน|รหัสลับ|-----BEGIN [A-Z ]*PRIVATE KEY-----|sk-[A-Za-z0-9]{20,}|ghp_[A-Za-z0-9]{20,})' then
    raise exception 'Do not store credentials in agent memory' using errcode='22023';
  end if;
  return new;
end $$;
revoke all on function private.validate_agent_memory_content() from public,anon,authenticated,service_role;
create trigger agent_memory_content_guard before insert or update of content on public.agent_memories
  for each row execute function private.validate_agent_memory_content();
create trigger agent_memory_proposal_content_guard before insert or update of content on public.agent_memory_proposals
  for each row execute function private.validate_agent_memory_content();

create or replace function public.confirm_agent_memory(p_org_id uuid, p_proposal_id uuid)
returns uuid language plpgsql security definer set search_path = '' as $$
declare proposal public.agent_memory_proposals; memory_id uuid; source_agent uuid;
begin
  if not private.has_any_module(p_org_id,array['assistant']) then
    raise exception 'Agent access denied' using errcode='42501';
  end if;
  select * into proposal from public.agent_memory_proposals
    where id=p_proposal_id and org_id=p_org_id and user_id=auth.uid() for update;
  if not found then raise exception 'Memory proposal not found' using errcode='P0002'; end if;
  if proposal.confirmed_at is not null then
    select id into memory_id from public.agent_memories where id=proposal.id and user_id=auth.uid() and org_id=p_org_id;
    return memory_id;
  end if;
  if proposal.expires_at <= now() then raise exception 'Memory proposal expired' using errcode='22023'; end if;
  select agent_id into source_agent from public.agent_conversations
    where id=proposal.conversation_id and org_id=p_org_id and user_id=auth.uid() for share;
  if not found then raise exception 'Memory source not found' using errcode='P0002'; end if;
  insert into public.agent_memories(id,org_id,user_id,content,agent_id,source_conversation_id)
    values(proposal.id,p_org_id,auth.uid(),proposal.content,source_agent,proposal.conversation_id);
  update public.agent_memory_proposals set confirmed_at=now() where id=proposal.id;
  return proposal.id;
end $$;

create function public.edit_agent_memory(p_org_id uuid,p_memory_id uuid,p_revision integer,p_content text,p_kind text,p_confidence numeric)
returns uuid language plpgsql security definer set search_path = '' as $$
declare memory_id uuid;
begin
  if not private.has_any_module(p_org_id,array['assistant']) then
    raise exception 'Agent access denied' using errcode='42501';
  end if;
  update public.agent_memories set content=btrim(p_content),kind=p_kind,confidence=p_confidence,
    revision=revision+1,updated_at=now()
    where id=p_memory_id and org_id=p_org_id and user_id=auth.uid() and revision=p_revision returning id into memory_id;
  if memory_id is null then raise exception 'Memory changed or unavailable' using errcode='40001'; end if;
  return memory_id;
end $$;
revoke all on function public.edit_agent_memory(uuid,uuid,integer,text,text,numeric) from public,anon,service_role;
grant execute on function public.edit_agent_memory(uuid,uuid,integer,text,text,numeric) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'agent_memories',column_name,'personal','unverified',true
from information_schema.columns where table_schema='public' and table_name='agent_memories'
  and column_name in ('agent_id','source_conversation_id','kind','confidence','revision','updated_at');
