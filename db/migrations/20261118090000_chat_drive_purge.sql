-- Permanent drive deletion removes the attachment link while preserving the conversation.
alter table public.chat_messages drop constraint chat_messages_org_id_file_id_fkey;
alter table public.chat_messages add constraint chat_messages_org_id_file_id_fkey
  foreign key(org_id,file_id) references public.drive_files(org_id,id) on delete set null(file_id);

create function private.chat_attachment_removed()
returns trigger language plpgsql security definer set search_path='' as $$
begin
  update public.chat_channels set activity_seq=activity_seq+1 where id=new.channel_id;
  return new;
end;
$$;
revoke all on function private.chat_attachment_removed() from public,anon,authenticated,service_role;
-- Message revisions already advance activity through their RPC.
create trigger chat_attachment_removed after update of file_id on public.chat_messages
  for each row when (old.file_id is distinct from new.file_id and old.revision=new.revision)
  execute function private.chat_attachment_removed();
