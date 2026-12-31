-- Drive stores HTML pages and zip archives. Both are download-only: the file
-- route previews inline only images, PDF and plain text, and every response
-- carries Content-Security-Policy: sandbox, so stored HTML never runs in the app.
alter table public.drive_file_versions drop constraint drive_file_versions_content_type_check;
alter table public.drive_file_versions add constraint drive_file_versions_content_type_check check(content_type in (
  'application/pdf','image/jpeg','image/png','image/webp','text/plain','text/csv',
  'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
  'application/vnd.openxmlformats-officedocument.presentationml.presentation',
  'text/html','application/zip'));
