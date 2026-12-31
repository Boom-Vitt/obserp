-- PostgreSQL text already rejects NUL. Calling chr(0) instead rejects valid
-- profiles and approvals before their notification events can be produced.
alter table public.agent_profiles drop constraint agent_profiles_standing_instructions_check;
alter table public.agent_profiles add constraint agent_profiles_standing_instructions_check
  check (length(standing_instructions)<=4000);
alter table public.agent_approvals drop constraint agent_approvals_title_check;
alter table public.agent_approvals add constraint agent_approvals_title_check
  check (length(btrim(title)) between 1 and 200);
alter table public.agent_approvals drop constraint agent_approvals_decision_note_check;
alter table public.agent_approvals add constraint agent_approvals_decision_note_check
  check (decision_note is null or length(btrim(decision_note)) between 1 and 1000);

do $$
declare signature text; original text; corrected text;
begin
  foreach signature in array array[
    'public.upsert_agent_profile(uuid,uuid,text,text[],text,bigint)',
    'public.propose_agent_approval(uuid,text,text,text,jsonb,bigint,uuid)',
    'public.decide_agent_approval(uuid,uuid,text,text)'
  ] loop
    original:=pg_get_functiondef(signature::regprocedure);
    corrected:=regexp_replace(original,' or position\(chr\(0\) in (v_instructions|v_clean_title|v_clean_note)\) > 0','','g');
    if corrected=original then raise exception 'Expected invalid text check in %',signature; end if;
    execute corrected;
  end loop;
end;
$$;
