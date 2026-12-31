-- Fake staff and charts only. Example Doctor 01 is on the care team of Somsri Example (HN-000001).
-- Example Doctor 02 is a practitioner with no standing access. Example Clerk 01 is clinic staff.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.vn(n int) returns uuid language sql immutable as $$
  select ('c3310000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.vn_as(n int) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims', json_build_object('sub', pg_temp.vn(n), 'role', 'authenticated', 'aal', 'aal1')::text, true);
end $$;

insert into auth.users(id) select pg_temp.vn(n) from generate_series(1, 6) n;
insert into public.organizations(id, name, slug) values
  (pg_temp.vn(10), 'Example Clinic Co., Ltd.', 'example-clinic-vn'),
  (pg_temp.vn(11), 'Example Other Clinic Co., Ltd.', 'example-other-clinic-vn');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.vn(10), pg_temp.vn(1), 'owner'),
  (pg_temp.vn(10), pg_temp.vn(2), 'member'),
  (pg_temp.vn(10), pg_temp.vn(3), 'member'),
  (pg_temp.vn(10), pg_temp.vn(4), 'member'),
  (pg_temp.vn(10), pg_temp.vn(5), 'admin'),
  (pg_temp.vn(11), pg_temp.vn(6), 'owner');

select is((select count(*) from pg_catalog.pg_class c
  join pg_catalog.pg_namespace n on n.oid = c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid = c.oid and a.attnum > 0 and not a.attisdropped
  left join public.privacy_classification p on p.table_name = c.relname and p.column_name = a.attname
  where n.nspname = 'public' and c.relname in ('clinic_visit_notes','clinic_visit_note_versions','clinic_visit_note_attachments')
    and p.table_name is null), 0::bigint, 'every visit-note column is classified');
select ok(not has_table_privilege('authenticated', 'public.clinic_visit_notes', 'SELECT'), 'notes are not directly readable');
select ok(not has_table_privilege('authenticated', 'public.clinic_visit_note_versions', 'SELECT'), 'note text is not directly readable');
select ok(not has_table_privilege('authenticated', 'public.clinic_visit_note_versions', 'INSERT'), 'versions cannot be inserted directly');
select ok(not has_table_privilege('authenticated', 'public.clinic_visit_note_versions', 'UPDATE'), 'versions cannot be edited directly');
select ok(not has_table_privilege('authenticated', 'public.clinic_visit_notes', 'DELETE'), 'notes cannot be deleted directly');
select ok(not has_table_privilege('authenticated', 'public.clinic_visit_note_attachments', 'SELECT'), 'attachment rows are not directly readable');
select ok(not has_table_privilege('service_role', 'public.clinic_visit_note_versions', 'SELECT'), 'the service role cannot read note text');
select ok(not has_function_privilege('anon', 'public.list_clinic_visit_notes(uuid,uuid)', 'execute'), 'anonymous cannot list notes');
select ok(not has_function_privilege('service_role', 'public.list_clinic_visit_notes(uuid,uuid)', 'execute'), 'the service role cannot list notes');
select ok(not has_function_privilege('anon', 'public.create_clinic_visit_note(uuid,uuid,date,text,text,text,text,text,text)', 'execute'), 'anonymous cannot write a note');
select ok(not has_function_privilege('authenticated', 'private.clinic_note_gate(uuid,uuid,boolean)', 'execute'), 'the access rule cannot be called directly');
select ok((select not public from storage.buckets where id = 'clinic-note-attachments'), 'the attachment bucket is private');

select pg_temp.vn_as(1);
set local role authenticated;
select lives_ok($$select public.set_business_type(pg_temp.vn(10), 'clinic', 'general', false)$$, 'owner selects the clinic preset');
select lives_ok($$select public.set_member_roles(pg_temp.vn(10), pg_temp.vn(2), array['practitioner'])$$, 'owner assigns Example Doctor 01');
select lives_ok($$select public.set_member_roles(pg_temp.vn(10), pg_temp.vn(3), array['clinic_staff'])$$, 'owner assigns Example Clerk 01');
select lives_ok($$select public.set_member_roles(pg_temp.vn(10), pg_temp.vn(4), array['practitioner'])$$, 'owner assigns Example Doctor 02');
select lives_ok($$select public.register_health_record(pg_temp.vn(10), 'HN-000001', 'Somsri Example', 'Synthetic chart one')$$, 'owner registers Somsri Example');
select lives_ok($$select public.register_health_record(pg_temp.vn(10), 'HN-000002', 'Somchai Example', 'Synthetic chart two')$$, 'owner registers Somchai Example');
reset role;
select set_config('vn.somsri', (select id::text from public.health_records where org_id = pg_temp.vn(10) and hn = 'HN-000001'), true);
select set_config('vn.somchai', (select id::text from public.health_records where org_id = pg_temp.vn(10) and hn = 'HN-000002'), true);
set local role authenticated;
select lives_ok(format('select public.set_health_care_team(%L, %L, %L, true)', pg_temp.vn(10), current_setting('vn.somsri'), pg_temp.vn(2)), 'owner puts Example Doctor 01 on the care team');

-- Access is restricted to the clinical role with a link to the chart.
select throws_ok(format($$select public.create_clinic_visit_note(%L, %L, current_date, null, 'general', 'Owner text', '', '', '')$$, pg_temp.vn(10), current_setting('vn.somsri')), '42501', 'Visit notes need a clinical role', 'an owner cannot write a visit note');
select throws_ok(format('select public.list_clinic_visit_notes(%L, %L)', pg_temp.vn(10), current_setting('vn.somsri')), '42501', 'Visit notes need a clinical role', 'an owner cannot read visit notes');
select is(public.list_clinic_charts(pg_temp.vn(10)), '[]'::jsonb, 'an owner sees no charts to write on');
select pg_temp.vn_as(5);
select throws_ok(format('select public.list_clinic_visit_notes(%L, %L)', pg_temp.vn(10), current_setting('vn.somsri')), '42501', 'Visit notes need a clinical role', 'an admin cannot read visit notes');
select pg_temp.vn_as(3);
select throws_ok(format('select public.list_clinic_visit_notes(%L, %L)', pg_temp.vn(10), current_setting('vn.somsri')), '42501', 'Visit notes need a clinical role', 'Example Clerk 01 cannot read visit notes');
select throws_ok(format('select public.list_clinic_charts(%L)', pg_temp.vn(10)), '42501', 'Emergency records access is required', 'Example Clerk 01 cannot list charts');
select throws_ok($$select * from public.clinic_visit_note_versions$$, '42501', null, 'a clerk cannot read the note table');
select pg_temp.vn_as(4);
select throws_ok(format('select public.list_clinic_visit_notes(%L, %L)', pg_temp.vn(10), current_setting('vn.somsri')), '42501', 'Visit note access denied', 'a practitioner outside the care team cannot read visit notes');
select throws_ok(format($$select public.create_clinic_visit_note(%L, %L, current_date, null, 'general', 'Not my patient', '', '', '')$$, pg_temp.vn(10), current_setting('vn.somsri')), '42501', 'Visit note access denied', 'a practitioner outside the care team cannot write a visit note');
select is(public.list_clinic_charts(pg_temp.vn(10)), '[]'::jsonb, 'a practitioner with no care team sees no charts');
select pg_temp.vn_as(6);
select throws_ok(format('select public.list_clinic_visit_notes(%L, %L)', pg_temp.vn(10), current_setting('vn.somsri')), '42501', 'Visit notes need a clinical role', 'another workspace cannot read visit notes');

-- The care-team practitioner writes a note.
select pg_temp.vn_as(2);
select throws_ok($$select * from public.clinic_visit_note_versions$$, '42501', null, 'a practitioner cannot read the note table directly');
select is(jsonb_array_length(public.list_clinic_charts(pg_temp.vn(10))), 1, 'Example Doctor 01 sees the one care-team chart');
select is(public.list_clinic_charts(pg_temp.vn(10))->0->>'hn', 'HN-000001', 'the chart list carries the hospital number');
select is(public.list_clinic_charts(pg_temp.vn(10))->0->'lastVisit', 'null'::jsonb, 'a chart without visits has no visit date');
select throws_ok(format($$select public.create_clinic_visit_note(%L, %L, current_date, null, 'general', '  ', '', '', '')$$, pg_temp.vn(10), current_setting('vn.somsri')), '22023', null, 'an empty note is refused');
select throws_ok(format($$select public.create_clinic_visit_note(%L, %L, (now() at time zone 'Asia/Bangkok')::date + 1, null, 'general', 'Future visit', '', '', '')$$, pg_temp.vn(10), current_setting('vn.somsri')), '22023', 'A visit date is required and cannot be in the future', 'tomorrow''s visit date is refused');
select throws_ok(format($$select public.create_clinic_visit_note(%L, %L, current_date, 'bad ref', 'general', 'Synthetic', '', '', '')$$, pg_temp.vn(10), current_setting('vn.somsri')), '22023', 'Encounter reference is invalid', 'an encounter reference cannot contain spaces');
select throws_ok(format($$select public.create_clinic_visit_note(%L, %L, current_date, null, 'general', repeat('x', 4001), '', '', '')$$, pg_temp.vn(10), current_setting('vn.somsri')), '22023', null, 'an oversized section is refused');
select lives_ok(format($$select public.create_clinic_visit_note(%L, %L, current_date, 'ENC-331001', 'general', 'Synthetic cough for three days', 'Temp 37.2 C', 'Synthetic common cold', 'Rest and fluids')$$, pg_temp.vn(10), current_setting('vn.somsri')), 'Example Doctor 01 records a visit note');
select throws_ok(format($$select public.create_clinic_visit_note(%L, %L, current_date, null, 'general', 'Not on this care team', '', '', '')$$, pg_temp.vn(10), current_setting('vn.somchai')), '42501', 'Visit note access denied', 'care-team access does not open another chart');
reset role;
select set_config('vn.note', (select id::text from public.clinic_visit_notes where org_id = pg_temp.vn(10)), true);
select is((select count(*) from public.clinic_visit_notes where org_id = pg_temp.vn(10)), 1::bigint, 'refused notes are not stored');
select is((select count(*) from public.personal_access_log where org_id = pg_temp.vn(10)), 0::bigint, 'writing a note is not a chart view');
select ok(not exists(select 1 from public.audit_log where org_id = pg_temp.vn(10) and entity = 'clinic_visit_note'
  and (summary like '%cough%' or meta::text like '%cough%' or meta::text like '%Somsri%' or meta::text like '%HN-%')), 'the activity row omits note text and the patient');
set local role authenticated;

select pg_temp.vn_as(2);
select is(public.list_clinic_visit_notes(pg_temp.vn(10), current_setting('vn.somsri')::uuid)->'chart'->>'displayName', 'Somsri Example', 'the care team reads the chart header');
select is(public.list_clinic_visit_notes(pg_temp.vn(10), current_setting('vn.somsri')::uuid)->'notes'->0->'versions'->0->>'assessment', 'Synthetic common cold', 'the care team reads the SOAP text');
select is(public.list_clinic_visit_notes(pg_temp.vn(10), current_setting('vn.somsri')::uuid)->'notes'->0->>'encounterRef', 'ENC-331001', 'the note keeps its encounter reference');
select is(public.list_clinic_charts(pg_temp.vn(10))->0->>'lastVisit', current_date::text, 'the chart list carries the latest visit date');

-- Amendments keep history.
select throws_ok(format($$select public.amend_clinic_visit_note(%L, %L, '  ', 'Synthetic cough for five days', 'Temp 37.2 C', 'Synthetic common cold', 'Rest and fluids')$$, pg_temp.vn(10), current_setting('vn.note')), '22023', 'An amendment needs a reason', 'an amendment needs a reason');
select throws_ok(format($$select public.amend_clinic_visit_note(%L, %L, 'No change', 'Synthetic cough for three days', 'Temp 37.2 C', 'Synthetic common cold', 'Rest and fluids')$$, pg_temp.vn(10), current_setting('vn.note')), '22023', 'An amendment must change the note', 'an amendment must change the note');
select is((select public.amend_clinic_visit_note(pg_temp.vn(10), current_setting('vn.note')::uuid, 'Corrected the duration', 'Synthetic cough for five days', 'Temp 37.2 C', 'Synthetic common cold', 'Rest and fluids')), 2, 'the first amendment is version 2');
select is(jsonb_array_length(public.list_clinic_visit_notes(pg_temp.vn(10), current_setting('vn.somsri')::uuid)->'notes'->0->'versions'), 2, 'both versions are listed');
select is(public.list_clinic_visit_notes(pg_temp.vn(10), current_setting('vn.somsri')::uuid)->'notes'->0->'versions'->0->>'subjective', 'Synthetic cough for five days', 'the newest version comes first');
select is(public.list_clinic_visit_notes(pg_temp.vn(10), current_setting('vn.somsri')::uuid)->'notes'->0->'versions'->0->>'reason', 'Corrected the duration', 'the amendment shows its reason');
select is(public.list_clinic_visit_notes(pg_temp.vn(10), current_setting('vn.somsri')::uuid)->'notes'->0->'versions'->1->>'subjective', 'Synthetic cough for three days', 'the original text stays in the history');
select pg_temp.vn_as(4);
select throws_ok(format($$select public.amend_clinic_visit_note(%L, %L, 'Not my patient', 'Changed', '', '', '')$$, pg_temp.vn(10), current_setting('vn.note')), '42501', 'Visit note access denied', 'a practitioner outside the care team cannot amend');
select pg_temp.vn_as(1);
select throws_ok(format($$select public.amend_clinic_visit_note(%L, %L, 'Owner edit', 'Changed', '', '', '')$$, pg_temp.vn(10), current_setting('vn.note')), '42501', 'Visit notes need a clinical role', 'an owner cannot amend');

-- Notes cannot be changed or deleted, even by a privileged database role.
reset role;
select throws_ok($$update public.clinic_visit_note_versions set subjective = 'Rewritten' where org_id = pg_temp.vn(10)$$, '42501', 'Visit notes are append-only', 'a stored version cannot be rewritten');
select throws_ok($$delete from public.clinic_visit_note_versions where org_id = pg_temp.vn(10)$$, '42501', 'Visit notes are append-only', 'a stored version cannot be deleted');
select throws_ok($$delete from public.clinic_visit_notes where org_id = pg_temp.vn(10)$$, '42501', 'Visit notes are append-only', 'a note cannot be deleted');
select throws_ok($$update public.clinic_visit_notes set visit_date = current_date - 1 where org_id = pg_temp.vn(10)$$, '42501', 'Visit notes are append-only', 'a note header cannot be changed');
select is((select count(*) from public.personal_access_log where org_id = pg_temp.vn(10) and view = 'care_team'), 7::bigint, 'each note read writes one access-log row');
set local role authenticated;

-- Attachments.
select pg_temp.vn_as(2);
select throws_ok(format($$select public.add_clinic_note_attachment(%L, %L, pg_temp.vn(40), 'lab.exe', 100, 'application/octet-stream')$$, pg_temp.vn(10), current_setting('vn.note')), '22023', 'The attachment is invalid', 'an unsupported file type is refused');
select throws_ok(format($$select public.add_clinic_note_attachment(%L, %L, pg_temp.vn(40), 'a/b.pdf', 100, 'application/pdf')$$, pg_temp.vn(10), current_setting('vn.note')), '22023', 'The attachment is invalid', 'a filename cannot hold a path');
select lives_ok(format($$insert into storage.objects(bucket_id,name,owner_id,metadata) values ('clinic-note-attachments',%L,%L,'{"size":1200,"mimetype":"application/pdf"}')$$,
  pg_temp.vn(10)::text || '/' || current_setting('vn.note') || '/' || pg_temp.vn(40)::text,pg_temp.vn(2)), 'the care team publishes matching object metadata first');
select lives_ok(format($$select public.add_clinic_note_attachment(%L, %L, pg_temp.vn(40), 'synthetic-lab-result.pdf', 1200, 'application/pdf')$$, pg_temp.vn(10), current_setting('vn.note')), 'Example Doctor 01 attaches a file');
select is(public.list_clinic_visit_notes(pg_temp.vn(10), current_setting('vn.somsri')::uuid)->'notes'->0->'attachments'->0->>'filename', 'synthetic-lab-result.pdf', 'the attachment is listed on its note');
select is(public.read_clinic_note_attachment(pg_temp.vn(10), pg_temp.vn(40))->>'path', pg_temp.vn(10)::text || '/' || current_setting('vn.note') || '/' || pg_temp.vn(40)::text, 'the care team may download the attachment');
select ok(not private.can_add_clinic_note_attachment('not-a-path'), 'a malformed object name is refused');
select lives_ok(format($$insert into storage.objects(bucket_id, name, owner_id) values ('clinic-note-attachments', %L, %L)$$, pg_temp.vn(10)::text || '/' || current_setting('vn.note') || '/' || pg_temp.vn(41)::text, pg_temp.vn(2)), 'the care team may store an object for its note');
select is((select count(*) from storage.objects where bucket_id = 'clinic-note-attachments'), 0::bigint, 'stored objects cannot be read around the access log, even by the care team');
select throws_ok(format($$insert into public.audit_log(org_id, actor_id, entity, action, summary) values (%L, %L, 'clinic_visit_note', 'clinic_visit_note_amended', 'Forged')$$, pg_temp.vn(10), pg_temp.vn(2)), '42501', null, 'a visit-note activity row cannot be forged');
select pg_temp.vn_as(4);
select throws_ok(format('select public.read_clinic_note_attachment(%L, %L)', pg_temp.vn(10), pg_temp.vn(40)), '42501', 'Visit note access denied', 'a practitioner outside the care team cannot download');
select throws_ok(format($$select public.add_clinic_note_attachment(%L, %L, pg_temp.vn(42), 'other.pdf', 100, 'application/pdf')$$, pg_temp.vn(10), current_setting('vn.note')), '42501', 'Visit note access denied', 'a practitioner outside the care team cannot attach');
select throws_ok(format($$insert into storage.objects(bucket_id, name, owner_id) values ('clinic-note-attachments', %L, %L)$$, pg_temp.vn(10)::text || '/' || current_setting('vn.note') || '/' || pg_temp.vn(43)::text, pg_temp.vn(4)), '42501', null, 'a practitioner outside the care team cannot store an object');
select pg_temp.vn_as(1);
select throws_ok(format('select public.read_clinic_note_attachment(%L, %L)', pg_temp.vn(10), pg_temp.vn(40)), '42501', 'Visit notes need a clinical role', 'an owner cannot download');
select throws_ok(format($$insert into storage.objects(bucket_id, name, owner_id) values ('clinic-note-attachments', %L, %L)$$, pg_temp.vn(10)::text || '/' || current_setting('vn.note') || '/' || pg_temp.vn(44)::text, pg_temp.vn(1)), '42501', null, 'an owner cannot store an object');
reset role;
select is((select count(*) from storage.objects where bucket_id = 'clinic-note-attachments'), 2::bigint, 'only the care-team objects were stored');
select throws_ok($$delete from public.clinic_visit_note_attachments where org_id = pg_temp.vn(10)$$, '42501', 'Visit notes are append-only', 'an attachment row cannot be deleted');
set local role authenticated;

-- An open emergency grant gives the same access for its window, and nothing after it.
select pg_temp.vn_as(4);
select lives_ok($$select public.grant_break_glass(pg_temp.vn(10), 'HN-000001', 'urgent_treatment', 'Synthetic urgent cover', null, 'Emergency')$$, 'Example Doctor 02 opens an emergency grant');
select is(public.list_clinic_visit_notes(pg_temp.vn(10), current_setting('vn.somsri')::uuid)->'chart'->>'access', 'break_glass', 'the grant opens the visit notes');
select is(public.list_clinic_charts(pg_temp.vn(10))->0->>'access', 'break_glass', 'the granted chart is listed');
select is((select public.amend_clinic_visit_note(pg_temp.vn(10), current_setting('vn.note')::uuid, 'Emergency update', 'Synthetic cough for five days', 'Temp 38.4 C', 'Synthetic common cold', 'Rest and fluids')), 3, 'the grant allows an amendment');
reset role;
select is((select count(*) from public.personal_access_log where org_id = pg_temp.vn(10) and view = 'break_glass' and purpose_code = 'urgent_treatment' and grant_id is not null), 1::bigint, 'a read under the grant is logged against the grant');
update public.break_glass_grants set starts_at = now() - interval '5 minutes', ends_at = now() - interval '1 second' where org_id = pg_temp.vn(10);
set local role authenticated;
select pg_temp.vn_as(4);
select throws_ok(format('select public.list_clinic_visit_notes(%L, %L)', pg_temp.vn(10), current_setting('vn.somsri')), '42501', 'Visit note access denied', 'an expired grant cannot read visit notes');

-- Losing the clinical role closes access even while on the care team.
select pg_temp.vn_as(1);
select lives_ok($$select public.set_member_roles(pg_temp.vn(10), pg_temp.vn(2), array['clinic_staff'])$$, 'owner moves Example Doctor 01 to clinic staff');
select pg_temp.vn_as(2);
select throws_ok(format('select public.list_clinic_visit_notes(%L, %L)', pg_temp.vn(10), current_setting('vn.somsri')), '42501', 'Visit notes need a clinical role', 'a former practitioner cannot read visit notes');

reset role;
select is((select count(*) from public.clinic_visit_note_versions where org_id = pg_temp.vn(10)), 3::bigint, 'all three versions are stored');
select is((select count(distinct author_id) from public.clinic_visit_note_versions where org_id = pg_temp.vn(10)), 2::bigint, 'each version keeps its own author');

select * from finish();
rollback;
