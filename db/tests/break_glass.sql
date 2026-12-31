-- Fake staff and charts only. Example Doctor 01 is the practitioner. Example Clerk 01 is not eligible.
-- Patients are Somsri Example (HN-000001) and Somchai Example (HN-000002).
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.bg(n int) returns uuid language sql immutable as $$
  select ('c3530000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.bg_as(n int) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims', json_build_object('sub', pg_temp.bg(n), 'role', 'authenticated', 'aal', 'aal1')::text, true);
end $$;

insert into auth.users(id) select pg_temp.bg(n) from generate_series(1, 5) n;
insert into public.organizations(id, name, slug) values
  (pg_temp.bg(10), 'Example Hospital Co., Ltd.', 'example-hospital-bg'),
  (pg_temp.bg(11), 'Example Shop Co., Ltd.', 'example-shop-bg');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.bg(10), pg_temp.bg(1), 'owner'),
  (pg_temp.bg(10), pg_temp.bg(2), 'member'),
  (pg_temp.bg(10), pg_temp.bg(3), 'member'),
  (pg_temp.bg(10), pg_temp.bg(5), 'admin'),
  (pg_temp.bg(11), pg_temp.bg(4), 'owner'),
  (pg_temp.bg(11), pg_temp.bg(2), 'member');

select is((select count(*) from pg_catalog.pg_class c
  join pg_catalog.pg_namespace n on n.oid = c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid = c.oid and a.attnum > 0 and not a.attisdropped
  left join public.privacy_classification p on p.table_name = c.relname and p.column_name = a.attname
  where n.nspname = 'public' and c.relname in (
    'health_records','health_care_team','break_glass_settings','break_glass_grants','break_glass_reviews','security_events','personal_access_log'
  ) and p.table_name is null), 0::bigint, 'every break-glass column is classified');
select ok(not has_table_privilege('authenticated', 'public.health_records', 'SELECT'), 'charts are not directly readable');
select ok(not has_table_privilege('authenticated', 'public.health_records', 'INSERT'), 'charts cannot be inserted directly');
select ok(not has_table_privilege('anon', 'public.break_glass_grants', 'SELECT'), 'anonymous cannot read grants');
select ok(not has_table_privilege('authenticated', 'public.break_glass_grants', 'INSERT'), 'grants cannot be inserted directly');
select ok(not has_table_privilege('authenticated', 'public.break_glass_grants', 'UPDATE'), 'grants cannot be edited directly');
select ok(not has_table_privilege('authenticated', 'public.break_glass_grants', 'DELETE'), 'grants cannot be deleted directly');
select ok(not has_table_privilege('authenticated', 'public.break_glass_reviews', 'INSERT'), 'reviews cannot be inserted directly');
select ok(not has_table_privilege('authenticated', 'public.security_events', 'INSERT'), 'security events cannot be forged');
select ok(not has_table_privilege('authenticated', 'public.personal_access_log', 'INSERT'), 'access-log rows cannot be forged');
select ok(not has_function_privilege('anon', 'public.grant_break_glass(uuid,text,text,text,text,text)', 'execute'), 'anonymous cannot grant');
select ok(not has_function_privilege('service_role', 'public.read_health_record(uuid,uuid)', 'execute'), 'the service role cannot read a chart');
select ok(not has_function_privilege('service_role', 'public.grant_break_glass(uuid,text,text,text,text,text)', 'execute'), 'the service role cannot grant');
select ok(exists(select 1 from public.role_permissions where role_key = 'practitioner' and permission_key = 'records:access'), 'practitioners can open emergency records');
select ok(not exists(select 1 from public.role_permissions where role_key in ('sales','telesale','warehouse','hr','clinic_staff','member','accountant') and permission_key = 'records:access'), 'non-clinical roles have no emergency-record module');

select set_config('request.jwt.claims', json_build_object('sub', pg_temp.bg(1), 'role', 'authenticated', 'aal', 'aal1')::text, true);
set local role authenticated;
select lives_ok($$select public.set_business_type(pg_temp.bg(10), 'hospital', 'general', false)$$, 'owner selects the hospital preset');
select lives_ok($$select public.set_member_roles(pg_temp.bg(10), pg_temp.bg(2), array['practitioner'])$$, 'owner assigns Example Doctor 01');
select lives_ok($$select public.set_member_roles(pg_temp.bg(10), pg_temp.bg(3), array['clinic_staff'])$$, 'owner assigns Example Clerk 01');
select lives_ok($$select public.register_health_record(pg_temp.bg(10), 'HN-000001', 'Somsri Example', 'Synthetic note for emergency review')$$, 'owner registers Somsri Example');
select lives_ok($$select public.register_health_record(pg_temp.bg(10), 'HN-000002', 'Somchai Example', 'Synthetic standing-care note')$$, 'owner registers Somchai Example');
select throws_ok($$select public.register_health_record(pg_temp.bg(10), 'HN-000001', 'Somsri Example', 'Synthetic duplicate')$$, '23505', 'Hospital number already registered', 'a hospital number is unique in the workspace');
select throws_ok($$select public.grant_break_glass(pg_temp.bg(10), 'HN-000001', 'unconscious_patient', 'Owner is not the treating clinician', null, 'Emergency')$$, '42501', 'This role cannot grant emergency access', 'an owner cannot grant emergency access');

select pg_temp.bg_as(3);
select throws_ok($$select public.grant_break_glass(pg_temp.bg(10), 'HN-000001', 'unconscious_patient', 'Clerk should not open a chart', null, 'Emergency')$$, '42501', 'Emergency records access is required', 'Example Clerk 01 cannot grant');
select throws_ok($$select * from public.health_records$$, '42501', null, 'a clerk cannot read the chart table');

select pg_temp.bg_as(2);
select throws_ok($$select * from public.health_records$$, '42501', null, 'a practitioner cannot read the chart table');
select set_config('request.jwt.claims', json_build_object('sub', pg_temp.bg(2), 'role', 'authenticated')::text, true);
select throws_ok($$select public.grant_break_glass(pg_temp.bg(10), 'HN-000001', 'unconscious_patient', 'Missing assurance must fail', null, 'Emergency')$$, '42501', 'Emergency records access is required', 'a session without assurance cannot grant');
select pg_temp.bg_as(2);
select throws_ok($$select public.grant_break_glass(pg_temp.bg(10), 'HN-000001', 'unconscious_patient', '   ', null, 'Emergency')$$, '22023', 'A reason is required', 'a blank reason is refused');
select throws_ok($$select public.grant_break_glass(pg_temp.bg(10), 'HN-000001', 'not_a_code', 'A real reason that should not be stored', null, 'Emergency')$$, '22023', 'A reason code is required', 'an unknown reason code is refused');
select throws_ok($$select public.grant_break_glass(pg_temp.bg(10), 'HN-000001', 'unconscious_patient', 'Unconscious patient needs immediate synthetic care', 'bad ref', 'Emergency')$$, '22023', 'Encounter reference is invalid', 'an encounter reference cannot contain spaces');
select throws_ok($$select public.grant_break_glass(pg_temp.bg(10), 'HN-009999', 'unconscious_patient', 'No such chart', null, 'Emergency')$$, 'P0002', 'Record unavailable', 'an unknown chart is refused');

select pg_temp.bg_as(5);
select is((select count(*) from public.break_glass_grants where org_id = pg_temp.bg(10)), 0::bigint, 'refused grants are not stored');
select is((select count(*) from public.security_events where org_id = pg_temp.bg(10) and event = 'break_glass_granted'), 0::bigint, 'a refused grant writes no security event');

select pg_temp.bg_as(2);
select lives_ok($$select public.grant_break_glass(pg_temp.bg(10), 'HN-000001', 'unconscious_patient', 'Unconscious patient needs immediate synthetic care', 'ENC-100001', 'Emergency')$$, 'Example Doctor 01 grants access to Somsri Example');
select set_config('bg.grant1', (select id::text from public.break_glass_grants where org_id = pg_temp.bg(10) and hn = 'HN-000001' order by created_at limit 1), true);
select set_config('bg.somsri', (select record_id::text from public.break_glass_grants where id = current_setting('bg.grant1')::uuid), true);
select ok((select ends_at - starts_at from public.break_glass_grants where id = current_setting('bg.grant1')::uuid) between interval '239 minutes' and interval '241 minutes', 'the default window is four hours');
select ok((select review_due_at - created_at from public.break_glass_grants where id = current_setting('bg.grant1')::uuid) between interval '23 hours' and interval '25 hours', 'review is due within a day');
select is((select reason from public.break_glass_grants where id = current_setting('bg.grant1')::uuid), 'Unconscious patient needs immediate synthetic care', 'the grant stores the stated reason');
select throws_ok($$select public.grant_break_glass(pg_temp.bg(10), 'HN-000001', 'life_threatening', 'A second open grant must not extend the window', null, 'Emergency')$$, '22023', 'An emergency grant for this record is already open', 'an open grant cannot be stacked');

select pg_temp.bg_as(5);
select is((select count(*) from public.security_events where org_id = pg_temp.bg(10) and event = 'break_glass_granted'), 1::bigint, 'the grant writes one security event');
select is((select count(*) from public.personal_access_log where org_id = pg_temp.bg(10)), 0::bigint, 'the grant itself is not a chart view');
select ok(not exists(select 1 from public.security_events where org_id = pg_temp.bg(10) and (meta::text like '%Unconscious patient%' or meta::text like '%Somsri%' or meta::text like '%Synthetic note%' or meta::text like '%HN-%')), 'the security event omits the chart and the free-text reason');
select ok(not exists(select 1 from public.audit_log where org_id = pg_temp.bg(10) and action = 'break_glass_granted' and (summary like '%Unconscious patient%' or meta::text like '%Unconscious patient%' or meta::text like '%Somsri%' or meta::text like '%HN-%')), 'the activity row omits the chart and the free-text reason');
select is((select count(*) from public.personal_access_log where org_id = pg_temp.bg(10)), 0::bigint, 'no chart has been viewed yet');

select pg_temp.bg_as(2);
select is((public.read_health_record(pg_temp.bg(10), current_setting('bg.somsri')::uuid)->>'displayName'), 'Somsri Example', 'the open grant reveals only the named chart');
select is((public.read_health_record(pg_temp.bg(10), current_setting('bg.somsri')::uuid)->>'summary'), 'Synthetic note for emergency review', 'the open grant reveals the chart text');
select throws_ok(format('select public.read_health_record(%L, (select id from public.health_records where hn = %L))', pg_temp.bg(10), 'HN-000002'), '42501', null, 'the chart id is not readable for the other patient');

reset role;
select set_config('bg.somchai', (select id::text from public.health_records where org_id = pg_temp.bg(10) and hn = 'HN-000002'), true);
set local role authenticated;
select pg_temp.bg_as(2);
select throws_ok(format('select public.read_health_record(%L, %L)', pg_temp.bg(10), current_setting('bg.somchai')), '42501', 'Record access denied', 'a grant for Somsri Example does not open Somchai Example');
select pg_temp.bg_as(3);
select throws_ok(format('select public.read_health_record(%L, %L)', pg_temp.bg(10), current_setting('bg.somsri')), '42501', 'Emergency records access is required', 'Example Clerk 01 cannot use someone else''s grant');
select pg_temp.bg_as(4);
select throws_ok(format('select public.read_health_record(%L, %L)', pg_temp.bg(10), current_setting('bg.somsri')), '42501', 'Emergency records access is required', 'another workspace cannot read the chart');

select pg_temp.bg_as(5);
select is((select count(*) from public.personal_access_log where org_id = pg_temp.bg(10) and view = 'break_glass' and purpose_code = 'unconscious_patient'), 2::bigint, 'each chart view during the grant writes one access-log row');
select ok(not exists(select 1 from public.personal_access_log where org_id = pg_temp.bg(10) and (purpose_code like '%Synthetic%' or record_type <> 'health_record')), 'the access log stores a reference and a reason code');
select lives_ok(format('select public.set_health_care_team(%L, %L, %L, true)', pg_temp.bg(10), current_setting('bg.somchai'), pg_temp.bg(2)), 'an admin assigns the doctor to Somchai Example');
select throws_ok(format('select public.set_health_care_team(%L, %L, %L, true)', pg_temp.bg(10), current_setting('bg.somsri'), pg_temp.bg(3)), '42501', 'Only a practitioner can be on a care team', 'Example Clerk 01 cannot join a care team');

select pg_temp.bg_as(2);
select is((public.read_health_record(pg_temp.bg(10), current_setting('bg.somchai')::uuid)->>'displayName'), 'Somchai Example', 'standing care-team access opens that chart');
select is((public.read_health_record(pg_temp.bg(10), current_setting('bg.somchai')::uuid)->>'access'), 'care_team', 'care-team reads are marked separately');
select throws_ok($$select public.grant_break_glass(pg_temp.bg(10), 'HN-000002', 'urgent_treatment', 'Already on the care team', null, 'Ward')$$, '22023', 'Standing care-team access does not need emergency access', 'standing access does not create a grant');

reset role;
update public.break_glass_grants set starts_at = now() - interval '5 minutes', ends_at = now() - interval '1 second' where id = current_setting('bg.grant1')::uuid;
set local role authenticated;
select pg_temp.bg_as(2);
select throws_ok(format('select public.read_health_record(%L, %L)', pg_temp.bg(10), current_setting('bg.somsri')), '42501', 'Record access denied', 'an expired grant cannot read the chart');
reset role;
update public.break_glass_grants set starts_at = now() + interval '30 minutes', ends_at = now() + interval '90 minutes', review_due_at = now() + interval '2 hours' where id = current_setting('bg.grant1')::uuid;
set local role authenticated;
select pg_temp.bg_as(2);
select throws_ok(format('select public.read_health_record(%L, %L)', pg_temp.bg(10), current_setting('bg.somsri')), '42501', 'Record access denied', 'a grant that has not started cannot read the chart');
reset role;
update public.break_glass_grants set starts_at = now() - interval '1 minute', ends_at = now() + interval '1 hour', review_due_at = now() + interval '2 hours' where id = current_setting('bg.grant1')::uuid;
set local role authenticated;
select pg_temp.bg_as(2);
select is((public.read_health_record(pg_temp.bg(10), current_setting('bg.somsri')::uuid)->>'access'), 'break_glass', 'a grant inside its window can read the chart again');
reset role;
update public.break_glass_grants set ends_at = now() - interval '1 second' where id = current_setting('bg.grant1')::uuid;
set local role authenticated;
select pg_temp.bg_as(5);
select is((select count(*) from public.personal_access_log where org_id = pg_temp.bg(10) and view = 'break_glass'), 3::bigint, 'denied reads after expiry do not add access-log rows');

select pg_temp.bg_as(2);
select is((select count(*) from public.personal_access_log), 0::bigint, 'a practitioner cannot read the access log');
select is((select count(*) from public.security_events), 0::bigint, 'a practitioner cannot read security events');
select lives_ok($$select public.grant_break_glass(pg_temp.bg(10), 'HN-000001', 'life_threatening', 'A later emergency after the first window', null, 'Ward')$$, 'a new grant is allowed after the previous one expires');
select set_config('bg.grant2', (select id::text from public.break_glass_grants where org_id = pg_temp.bg(10) and department = 'Ward'), true);
select throws_ok(format('select public.review_break_glass(%L, %L, %L, %L)', pg_temp.bg(10), current_setting('bg.grant1'), 'justified', 'The doctor must not close their own review'), '42501', 'Emergency records access is required', 'the grantee is not the reviewer');

select pg_temp.bg_as(5);
select is(jsonb_array_length(public.break_glass_queue(pg_temp.bg(10))), 2, 'the queue lists both unreviewed grants');
select ok(not (select bool_or((elem->>'overdue')::boolean) from jsonb_array_elements(public.break_glass_queue(pg_temp.bg(10))) elem), 'fresh grants are not overdue');
reset role;
update public.break_glass_grants set starts_at = now() - interval '2 hours', review_due_at = now() - interval '1 minute' where id = current_setting('bg.grant2')::uuid;
set local role authenticated;
select pg_temp.bg_as(5);
select is(((select elem->>'overdue' from jsonb_array_elements(public.break_glass_queue(pg_temp.bg(10))) elem where elem->>'id' = current_setting('bg.grant2'))::boolean), true, 'the queue warns when review is overdue');
select lives_ok(format('select public.review_break_glass(%L, %L, %L, %L)', pg_temp.bg(10), current_setting('bg.grant1'), 'justified', 'Synthetic review: the reason matches the stated emergency.'), 'the privacy officer records justified');
select is(jsonb_array_length(public.break_glass_queue(pg_temp.bg(10))), 1, 'a reviewed grant leaves the queue');
select is((select elem->>'department' from jsonb_array_elements(public.break_glass_queue(pg_temp.bg(10))) elem), 'Ward', 'the remaining queue row is the unreviewed grant');
select lives_ok(format('select public.review_break_glass(%L, %L, %L, %L)', pg_temp.bg(10), current_setting('bg.grant1'), 'not_justified', 'Synthetic follow-up: the first decision remains in the log.'), 'a later decision is appended');
select is((select count(*) from public.break_glass_reviews where grant_id = current_setting('bg.grant1')::uuid), 2::bigint, 'both review decisions remain');
select is((select notes from public.break_glass_reviews where grant_id = current_setting('bg.grant1')::uuid order by created_at, id limit 1), 'Synthetic review: the reason matches the stated emergency.', 'the first decision is unchanged');
select is((select count(*) from public.security_events where org_id = pg_temp.bg(10) and event = 'break_glass_granted'), 2::bigint, 'each grant still has one granted security event');
select is((select count(*) from public.security_events where org_id = pg_temp.bg(10) and event = 'break_glass_reviewed'), 2::bigint, 'each review writes one security event');
select ok(public.break_glass_summary(pg_temp.bg(10), (now() at time zone 'Asia/Bangkok')::date) @> '[{"department":"Emergency","grants":1,"justified":0,"notJustified":1,"unreviewed":0}]'::jsonb, 'the summary uses the latest Emergency decision');
select ok(public.break_glass_summary(pg_temp.bg(10), (now() at time zone 'Asia/Bangkok')::date) @> '[{"department":"Ward","grants":1,"justified":0,"notJustified":0,"unreviewed":1}]'::jsonb, 'the summary counts the unreviewed Ward grant');
select ok((public.break_glass_summary(pg_temp.bg(10), (now() at time zone 'Asia/Bangkok')::date))::text not like '%HN-%' and (public.break_glass_summary(pg_temp.bg(10), (now() at time zone 'Asia/Bangkok')::date))::text not like '%Somsri%' and (public.break_glass_summary(pg_temp.bg(10), (now() at time zone 'Asia/Bangkok')::date))::text not like '%Unconscious%' and (public.break_glass_summary(pg_temp.bg(10), (now() at time zone 'Asia/Bangkok')::date))::text not like '%Synthetic%', 'the monthly summary has no patient details');
select throws_ok('update public.break_glass_reviews set notes = ''changed''', '42501', null, 'a signed-in reviewer cannot edit a decision');
select throws_ok('delete from public.break_glass_reviews', '42501', null, 'a signed-in reviewer cannot delete a decision');

reset role;
select throws_ok($$update public.break_glass_reviews set notes = 'changed'$$, '42501', 'Break-glass audit rows are append-only', 'review rows stay append-only');
select throws_ok($$delete from public.break_glass_reviews$$, '42501', 'Break-glass audit rows are append-only', 'review rows cannot be removed');
select throws_ok($$update public.security_events set outcome = 'granted'$$, '42501', 'Security events are append-only', 'security events stay append-only');
select throws_ok($$delete from public.personal_access_log$$, '42501', 'Break-glass audit rows are append-only', 'access-log rows cannot be removed');
set local role authenticated;

select pg_temp.bg_as(3);
select throws_ok(format('select public.review_break_glass(%L, %L, %L, %L)', pg_temp.bg(10), current_setting('bg.grant2'), 'justified', 'A clerk must not review'), '42501', 'Emergency records access is required', 'Example Clerk 01 cannot review');

select pg_temp.bg_as(4);
select throws_ok($$select public.grant_break_glass(pg_temp.bg(11), 'HN-000003', 'other', 'An owner is not eligible yet', null, 'Emergency')$$, '42501', 'This role cannot grant emergency access', 'a shop owner without the practitioner role cannot grant');
select lives_ok($$select public.set_member_roles(pg_temp.bg(11), pg_temp.bg(2), array['practitioner'])$$, 'shop owner assigns Example Doctor 01');
select pg_temp.bg_as(2);
select throws_ok($$select public.grant_break_glass(pg_temp.bg(11), 'HN-000003', 'other', 'Manual enable is still off', null, 'Emergency')$$, '42501', 'Emergency access is not enabled for this workspace', 'a general workspace does not allow emergency access');
select pg_temp.bg_as(4);
select throws_ok($$select public.set_break_glass_settings(pg_temp.bg(11), true, 10, 24)$$, '22023', 'Emergency access settings are invalid', 'the window cannot be shorter than 15 minutes');
select lives_ok($$select public.set_break_glass_settings(pg_temp.bg(11), true, 30, 8)$$, 'the owner turns emergency access on');
select lives_ok($$select public.register_health_record(pg_temp.bg(11), 'HN-000003', 'Anan Example', 'Synthetic shop chart')$$, 'owner registers Anan Example');
select lives_ok($$select public.set_member_roles(pg_temp.bg(11), pg_temp.bg(4), array['owner','practitioner'])$$, 'the owner also holds the practitioner role');
select lives_ok($$select public.grant_break_glass(pg_temp.bg(11), 'HN-000003', 'other', 'Owner practitioner requests a short window', null, 'Emergency')$$, 'an eligible owner can grant when the switch is on');
select throws_ok($$select public.review_break_glass(pg_temp.bg(11), (select id from public.break_glass_grants where org_id = pg_temp.bg(11)), 'justified', 'Self review must fail')$$, '42501', 'You cannot review your own emergency access', 'the grantee cannot review their own grant');
select ok((select ends_at - starts_at from public.break_glass_grants where org_id = pg_temp.bg(11)) between interval '29 minutes' and interval '31 minutes', 'the owner-configured window is 30 minutes');
reset role;
select set_config('bg.anan', (select id::text from public.health_records where org_id = pg_temp.bg(11) and hn = 'HN-000003'), true);
set local role authenticated;
select pg_temp.bg_as(2);
select throws_ok(format('select public.read_health_record(%L, %L)', pg_temp.bg(11), current_setting('bg.anan')), '42501', 'Record access denied', 'another practitioner cannot use someone else''s grant');

select * from finish();
rollback;
