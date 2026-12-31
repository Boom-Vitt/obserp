-- Indexes for foreign keys created after 20261112010000.
create index if not exists privacy_retention_approved_by_fk_idx on public.privacy_retention (approved_by);
create index if not exists video_meeting_messages_org_id_sender_id_fk_idx on public.video_meeting_messages (org_id, sender_id);
create index if not exists video_meeting_participants_org_id_user_id_fk_idx on public.video_meeting_participants (org_id, user_id);
create index if not exists video_meeting_recordings_org_id_recorded_by_fk_idx on public.video_meeting_recordings (org_id, recorded_by);
create index if not exists video_meeting_signals_org_id_recipient_id_fk_idx on public.video_meeting_signals (org_id, recipient_id);
create index if not exists video_meeting_signals_org_id_sender_id_fk_idx on public.video_meeting_signals (org_id, sender_id);
create index if not exists video_meetings_org_id_activity_id_fk_idx on public.video_meetings (org_id, activity_id);
create index if not exists video_meetings_org_id_client_id_fk_idx on public.video_meetings (org_id, client_id);
create index if not exists video_meetings_org_id_organizer_id_fk_idx on public.video_meetings (org_id, organizer_id);
create index if not exists video_meetings_org_id_project_id_fk_idx on public.video_meetings (org_id, project_id);
create index if not exists org_positions_org_id_department_id_fk_idx on public.org_positions (org_id, department_id);
create index if not exists org_positions_user_id_org_id_fk_idx on public.org_positions (user_id, org_id);
