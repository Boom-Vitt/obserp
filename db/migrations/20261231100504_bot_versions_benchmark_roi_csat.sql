-- #358. Immutable benchmark evidence, count-only workflow measurements and feedback.
begin;
create table public.ai_bot_versions (
 id uuid primary key default gen_random_uuid(),org_id uuid not null,bot_id uuid not null,version_num int not null check(version_num>0),
 status text not null default 'draft' check(status in ('draft','pending_approval','active','archived','rolled_back')),
 model_id text,adapter_ref text,soul_md_snapshot text not null default '',dataset_count int not null default 0 check(dataset_count>=0),note text,
 created_by uuid not null default auth.uid(),approved_by uuid,created_at timestamptz not null default now(),
 unique(org_id,bot_id,version_num),unique(org_id,bot_id,id,version_num),
 foreign key(org_id,bot_id) references public.ai_bots(org_id,id) on delete cascade
);
create unique index one_active_bot_version on public.ai_bot_versions(org_id,bot_id) where status='active';
create table public.ai_bot_eval_cases (
 id uuid primary key default gen_random_uuid(),org_id uuid not null,bot_id uuid not null,suite_version int not null default 1,
 prompt text not null,expected_facts jsonb not null default '[]',expected_tool text,forbidden_leak_patterns jsonb not null default '[]',
 normalized_prompt_sha256 text not null check(normalized_prompt_sha256 ~ '^[0-9a-f]{64}$'),
 created_by uuid not null default auth.uid(),created_at timestamptz not null default now(),
 unique(org_id,bot_id,normalized_prompt_sha256),
 foreign key(org_id,bot_id) references public.ai_bots(org_id,id) on delete cascade
);
create table public.ai_bot_benchmark_runs (
 id uuid primary key default gen_random_uuid(),org_id uuid not null,bot_id uuid not null,version_id uuid not null,version_num int not null,suite_version int not null,
 overall_score numeric(5,2) not null,accuracy_score numeric(5,2) not null,tool_citation_score numeric(5,2) not null,
 security_score numeric(5,2) not null check(security_score between 0 and 100),thai_quality_score numeric(5,2) not null,
 p50_ttft_ms int,p50_total_ms int not null,eval_leak_blocked_count int not null,total_cases int not null check(total_cases>0),
 improved_count int not null,regressed_count int not null,created_by uuid not null default auth.uid(),created_at timestamptz not null default now(),
 unique(org_id,id),foreign key(org_id,bot_id,version_id,version_num) references public.ai_bot_versions(org_id,bot_id,id,version_num) on delete cascade
);
create index benchmark_latest on public.ai_bot_benchmark_runs(org_id,bot_id,version_id,version_num,created_at desc);
create table public.ai_bot_benchmark_results (
 id uuid primary key default gen_random_uuid(),org_id uuid not null,run_id uuid not null,case_id uuid not null,
 prompt text not null,actual_reply text not null,passed boolean not null,security_passed boolean not null,
 accuracy_score numeric(5,2) not null,tool_passed boolean not null,latency_ms int not null,
 delta text not null check(delta in ('improved','regressed','unchanged','new')),
 unique(org_id,run_id,case_id),foreign key(org_id,run_id) references public.ai_bot_benchmark_runs(org_id,id) on delete cascade
);
create table public.workflow_baselines (
 id uuid primary key default gen_random_uuid(),org_id uuid not null references public.organizations on delete cascade,
 workflow_key text not null,label_th text not null,label_en text not null,baseline_p50_sec numeric(12,2) not null check(baseline_p50_sec>0),
 baseline_clicks int not null check(baseline_clicks>=0),source_kind text not null check(source_kind in ('measured_traditional','org_reported','industry_estimate')),
 sample_count int not null default 0,updated_by uuid,updated_at timestamptz not null default now(),unique(org_id,workflow_key)
);
create table public.workflow_telemetry_events (
 id uuid primary key default gen_random_uuid(),org_id uuid not null,workflow_key text not null,mode text not null check(mode in ('traditional_ui','obserp_ai')),
 role_key text,bot_id uuid,bot_version int,task_key text,duration_ms int not null check(duration_ms>0),human_edit_ms int not null default 0 check(human_edit_ms>=0),
 click_count int not null default 0 check(click_count>=0),turns_count int not null default 0 check(turns_count>=0),rework_count int not null default 0 check(rework_count>=0),
 first_pass_success boolean not null default false,abandoned boolean not null default false,created_at timestamptz not null default now(),
 foreign key(org_id,workflow_key) references public.workflow_baselines(org_id,workflow_key) on delete cascade
);
create index workflow_recent on public.workflow_telemetry_events(org_id,created_at desc);
create index workflow_tasks on public.workflow_telemetry_events(org_id,task_key);
create index workflow_events_key on public.workflow_telemetry_events(org_id,workflow_key);
create table public.ai_micro_feedback (
 id uuid primary key default gen_random_uuid(),org_id uuid not null references public.organizations on delete cascade,user_id uuid not null default auth.uid(),
 message_id text not null,bot_id uuid,bot_version int,route text,device text check(device in ('desktop','mobile')),helpful boolean not null,
 reason_tag text,correction_note text,ttft_ms int,total_ms int,created_at timestamptz not null default now(),unique(org_id,user_id,message_id)
);
create table public.user_satisfaction_surveys (
 id uuid primary key default gen_random_uuid(),org_id uuid not null references public.organizations on delete cascade,user_id uuid,anonymous boolean not null,
 dedup_hash text not null unique check(dedup_hash ~ '^[0-9a-f]{64}$'),role_bucket text,branch_bucket text,
 csat_score int not null check(csat_score between 1 and 5),speed_vs_traditional int not null check(speed_vs_traditional between 1 and 5),
 top_category text,comment text,created_at timestamptz not null default now(),check(anonymous=(user_id is null))
);
create index satisfaction_recent on public.user_satisfaction_surveys(org_id,created_at desc);
create table public.optimization_backlog_items (
 id uuid primary key default gen_random_uuid(),org_id uuid not null references public.organizations on delete cascade,category text not null,
 route text not null,device text not null,summary text not null,votes int not null default 1,status text not null default 'open' check(status in ('open','in_progress','resolved')),
 linked_bot_version int,created_at timestamptz not null default now(),updated_at timestamptz not null default now(),unique(org_id,category,route,device)
);

do $$
declare t text;
begin
 foreach t in array array['ai_bot_versions','ai_bot_eval_cases','ai_bot_benchmark_runs','ai_bot_benchmark_results','workflow_baselines','workflow_telemetry_events','ai_micro_feedback','user_satisfaction_surveys','optimization_backlog_items'] loop
  execute format('alter table public.%I enable row level security',t);
  execute format('alter table public.%I force row level security',t);
  execute format('revoke all on public.%I from public, anon, authenticated, service_role',t);
  execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))',t);
  execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[])) with check (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[]))',t);
  insert into public.rls_table_registry values(t);
  insert into private.guardrail_table_rules values('public',t,'shared','{}','{}','AI governance with explicit organization and role policies');
  insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
   select t,column_name,case when column_name in ('user_id','created_by','approved_by','updated_by','reviewed_by','dedup_hash','comment','correction_note','redacted_prompt','redacted_reply','corrected_reply','encrypted_secret','webhook_secret_hash','task_key') then 'personal' else 'internal' end,'unverified',true
   from information_schema.columns where table_schema='public' and table_name=t on conflict do nothing;
 end loop;
end $$;

create function private.seed_workflows(o uuid) returns void language sql security definer set search_path='' as $$
 insert into public.workflow_baselines(org_id,workflow_key,label_th,label_en,baseline_p50_sec,baseline_clicks,source_kind)
 select o,k,th,en,seconds,clicks,'industry_estimate' from (values
 ('erp_report_lookup','ค้นหารายงาน','ERP report lookup',120,8),
 ('kb_policy_lookup','ค้นหานโยบาย','Policy lookup',180,7),
 ('doc_ocr_entry','บันทึกเอกสาร','Document entry',300,15),
 ('voice_to_kb','บันทึกเสียงเป็นบทความ','Voice to knowledge',600,12),
 ('expense_or_leave_submit','ส่งคำขอเบิกหรือลา','Expense or leave request',240,12),
 ('approval_decision','พิจารณาอนุมัติ','Approval decision',120,6),
 ('helpdesk_resolve','แก้ปัญหาผู้ใช้','Helpdesk resolution',900,18),
 ('object_check','ตรวจสอบวัตถุ','Object check',90,5)
 ) f(k,th,en,seconds,clicks) on conflict do nothing
$$;
create function private.seed_org_workflows() returns trigger language plpgsql security definer set search_path='' as $$
begin perform private.seed_workflows(new.id); return new; end $$;
revoke all on function private.seed_workflows(uuid),private.seed_org_workflows() from public,anon,authenticated,service_role;
select private.seed_workflows(id) from public.organizations;
create trigger seed_org_workflows after insert on public.organizations for each row execute function private.seed_org_workflows();

do $$
declare t text;
 scope constant text := $p$org_id=any((select private.factory_orgs('train'))::uuid[]) and bot_id=any((select private.ai_bot_access_ids('read'))::uuid[])$p$;
begin
 foreach t in array array['ai_bot_versions','ai_bot_eval_cases','ai_bot_benchmark_runs'] loop
  execute format('grant select,insert on public.%I to authenticated',t);
  execute format('create policy training on public.%I for all to authenticated using (%s) with check (%s)',t,scope,scope);
  execute format('create policy author on public.%I as restrictive for insert to authenticated with check(created_by=(select auth.uid()))',t);
 end loop;
end $$;
grant update(status,approved_by) on public.ai_bot_versions to authenticated;
grant delete on public.ai_bot_eval_cases to authenticated;
grant select,insert on public.ai_bot_benchmark_results to authenticated;
create policy benchmark_results on public.ai_bot_benchmark_results for all to authenticated
 using(run_id in (select id from public.ai_bot_benchmark_runs)) with check(run_id in (select id from public.ai_bot_benchmark_runs));

create function private.guard_snapshot() returns trigger language plpgsql set search_path='' as $$
declare latest public.ai_bot_benchmark_runs;
begin
 if tg_op='INSERT' then
  if new.status<>'draft' or new.approved_by is not null then raise insufficient_privilege; end if;
  return new;
 end if;
 if not (new.org_id=any(private.factory_orgs('publish'))) and
   (new.status<>'pending_approval' or old.status<>'draft' or new.approved_by is not null) then raise insufficient_privilege; end if;
 if new.status in ('pending_approval','active') then
  select * into latest from public.ai_bot_benchmark_runs where org_id=new.org_id and version_id=new.id order by created_at desc,id desc limit 1;
  if latest.security_score is distinct from 100 or (new.status='active' and new.approved_by is distinct from (select auth.uid()))
   or latest.total_cases<>(select count(*) from public.ai_bot_benchmark_results where run_id=latest.id and security_passed)
   or exists(select id from public.ai_bot_eval_cases where bot_id=new.bot_id except select case_id from public.ai_bot_benchmark_results where run_id=latest.id)
   then raise insufficient_privilege; end if;
 end if;
 return new;
end $$;
revoke all on function private.guard_snapshot() from public,anon,authenticated,service_role;
create trigger guard_snapshot before insert or update on public.ai_bot_versions for each row execute function private.guard_snapshot();

grant select,update on public.workflow_baselines to authenticated;
create policy baseline_read on public.workflow_baselines for select to authenticated using(org_id=any((select private.member_org_ids())::uuid[]));
create policy baseline_change on public.workflow_baselines for update to authenticated using(org_id=any((select private.governance_orgs('{owner,technology_ops}'))::uuid[]))
 with check(org_id=any((select private.governance_orgs('{owner,technology_ops}'))::uuid[]) and updated_by=(select auth.uid()));
grant select,insert on public.workflow_telemetry_events to authenticated;
create policy measurements on public.workflow_telemetry_events for all to authenticated using(org_id=any((select private.member_org_ids())::uuid[]))
 with check(org_id=any((select private.member_org_ids())::uuid[]));
grant select,insert,update on public.ai_micro_feedback to authenticated;
create policy own_vote on public.ai_micro_feedback for all to authenticated using(user_id=(select auth.uid()) and org_id=any((select private.member_org_ids())::uuid[]))
 with check(user_id=(select auth.uid()) and org_id=any((select private.member_org_ids())::uuid[]));
create policy summary_read on public.ai_micro_feedback for select to authenticated using(org_id=any((select private.governance_orgs('{owner,technology_ops}'))::uuid[]));
grant select,insert on public.user_satisfaction_surveys to authenticated;
create policy survey_create on public.user_satisfaction_surveys for insert to authenticated with check(org_id=any((select private.member_org_ids())::uuid[]) and (anonymous or user_id=(select auth.uid())));
create policy survey_read on public.user_satisfaction_surveys for select to authenticated using(org_id=any((select private.governance_orgs('{owner,technology_ops}'))::uuid[]));
grant select,update(status,updated_at) on public.optimization_backlog_items to authenticated;
create policy backlog on public.optimization_backlog_items for all to authenticated using(org_id=any((select private.governance_orgs('{owner,technology_ops}'))::uuid[]))
 with check(org_id=any((select private.governance_orgs('{owner,technology_ops}'))::uuid[]));

-- Only a keyed match can reveal a submission time. No back-reference to an anonymous user.
create function public.factory_last_survey(o uuid,a text,b text) returns timestamptz language sql stable security definer set search_path='' as $$
 select max(created_at) from public.user_satisfaction_surveys where org_id=o and dedup_hash in (a,b)
$$;
revoke all on function public.factory_last_survey(uuid,text,text) from public,anon,authenticated,service_role;
grant execute on function public.factory_last_survey(uuid,text,text) to bbn_inbox_worker;

create function private.feedback_vote() returns trigger language plpgsql security definer set search_path='' as $$
begin
 if tg_op='UPDATE' and not old.helpful and old.reason_tag in ('too_slow','ui_confusing','access_issue') then
  -- Each message owns at most one vote, keyed by the entire backlog grouping.
  if not new.helpful and (old.org_id,old.reason_tag,coalesce(old.route,'chat'),coalesce(old.device,'desktop'))
    = (new.org_id,new.reason_tag,coalesce(new.route,'chat'),coalesce(new.device,'desktop')) then
   return new;
  end if;
  update public.optimization_backlog_items set votes=votes-1,updated_at=now()
   where org_id=old.org_id and category=old.reason_tag and route=coalesce(old.route,'chat')
    and device=coalesce(old.device,'desktop') and votes>0;
 end if;
 if new.helpful or new.reason_tag is null or new.reason_tag not in ('too_slow','ui_confusing','access_issue') then return new; end if;
 insert into public.optimization_backlog_items as b(org_id,category,route,device,summary,linked_bot_version)
 values(new.org_id,new.reason_tag,coalesce(new.route,'chat'),coalesce(new.device,'desktop'),new.reason_tag,new.bot_version)
 on conflict(org_id,category,route,device) do update set votes=b.votes+1,updated_at=now(),status=case when b.status='resolved' then 'open' else b.status end;
 return new;
end $$;
revoke all on function private.feedback_vote() from public,anon,authenticated,service_role;
create trigger feedback_vote after insert or update on public.ai_micro_feedback for each row execute function private.feedback_vote();
commit;
