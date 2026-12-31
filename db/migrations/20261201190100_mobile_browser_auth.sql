-- Session credentials persist only as ciphertext; pairing credentials grant no session authority.
create table private.mobile_auth_handoffs (
  code_hash text primary key check (code_hash ~ '^[a-f0-9]{64}$'),
  challenge text not null check (challenge ~ '^[A-Za-z0-9_-]{43}$'),
  origin text not null,
  user_id uuid not null references auth.users(id) on delete cascade,
  session_id uuid not null references auth.sessions(id) on delete cascade,
  session_ciphertext text not null check (length(session_ciphertext) between 1 and 65536),
  expires_at timestamptz not null default (now() + interval '2 minutes')
);
create index mobile_auth_handoffs_user_idx on private.mobile_auth_handoffs(user_id);
create index mobile_auth_handoffs_session_idx on private.mobile_auth_handoffs(session_id);
revoke all on private.mobile_auth_handoffs from public, anon, authenticated, service_role;

create function public.save_mobile_auth_handoff(p_code_hash text, p_challenge text, p_origin text,
  p_user_id uuid, p_session_id uuid, p_ciphertext text)
returns void language plpgsql security definer set search_path = '' as $$
begin
  if not exists (select 1 from auth.sessions s where s.id = p_session_id and s.user_id = p_user_id
    and s.aal = 'aal2' and (s.not_after is null or s.not_after > now()))
    or not exists (select 1 from auth.mfa_factors where user_id = p_user_id and factor_type = 'totp' and status = 'verified') then
    raise exception 'Verified account session required' using errcode = '42501';
  end if;
  delete from private.mobile_auth_handoffs where expires_at <= now();
  insert into private.mobile_auth_handoffs(code_hash,challenge,origin,user_id,session_id,session_ciphertext)
    values(p_code_hash,p_challenge,p_origin,p_user_id,p_session_id,p_ciphertext);
end;
$$;
revoke all on function public.save_mobile_auth_handoff(text,text,text,uuid,uuid,text) from public, anon, authenticated;
grant execute on function public.save_mobile_auth_handoff(text,text,text,uuid,uuid,text) to service_role;

create function public.take_mobile_auth_handoff(p_code_hash text, p_challenge text, p_origin text)
returns text language sql security definer set search_path = '' as $$
  delete from private.mobile_auth_handoffs h
    where h.code_hash = p_code_hash and h.challenge = p_challenge and h.origin = p_origin and h.expires_at > now()
      and exists (select 1 from auth.sessions s where s.id = h.session_id and s.user_id = h.user_id
        and s.aal = 'aal2' and (s.not_after is null or s.not_after > now()))
      and exists (select 1 from auth.mfa_factors f where f.user_id = h.user_id and f.factor_type = 'totp' and f.status = 'verified')
  returning session_ciphertext;
$$;
revoke all on function public.take_mobile_auth_handoff(text,text,text) from public, anon, authenticated;
grant execute on function public.take_mobile_auth_handoff(text,text,text) to service_role;
