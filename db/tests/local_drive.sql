-- Human administrator: run on a disposable migrated database with the exact runtime roles.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.drive_id(n integer) returns uuid language sql immutable as $$
  select ('d51e0000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
-- The server commands leave their member in both claim settings, so a sign-in here replaces both.
create function pg_temp.act(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.drive_id(n))::text,true),
    set_config('request.jwt.claim.sub',pg_temp.drive_id(n)::text,true);
$$;
-- The ERP server records uploads and permanent deletions with its own credential, on behalf of a member.
create function pg_temp.upload(actor integer,folder uuid,file uuid,name text,version integer,size bigint) returns uuid language plpgsql as $$
declare made uuid;
begin
  perform set_config('role','service_role',true);
  made:=public.drive_record_upload(pg_temp.drive_id(10),pg_temp.drive_id(actor),folder,file,name,pg_temp.drive_id(version),size,'text/plain',repeat('a',64));
  perform set_config('role','none',true);
  return made;
end $$;
create function pg_temp.purge(actor integer,folder uuid,file uuid) returns void language plpgsql as $$
begin
  perform set_config('role','service_role',true);
  perform public.drive_purge_item(pg_temp.drive_id(10),pg_temp.drive_id(actor),folder,file);
  perform set_config('role','none',true);
end $$;
-- 1 workspace owner, 2 creator, 3 teammate, 4 other workspace, 5 accountant, 6 member with a custom role.
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.drive_id(1),'drive-owner@example.invalid',now()),
  (pg_temp.drive_id(2),'drive-creator@example.invalid',now()),
  (pg_temp.drive_id(3),'drive-teammate@example.invalid',now()),
  (pg_temp.drive_id(4),'drive-outsider@example.invalid',now()),
  (pg_temp.drive_id(5),'drive-accountant@example.invalid',now()),
  (pg_temp.drive_id(6),'drive-auditor@example.invalid',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.drive_id(10),'Drive workspace','drive-test-a'),
  (pg_temp.drive_id(20),'Other drive workspace','drive-test-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.drive_id(10),pg_temp.drive_id(1),'owner'),
  (pg_temp.drive_id(10),pg_temp.drive_id(2),'member'),
  (pg_temp.drive_id(10),pg_temp.drive_id(3),'member'),
  (pg_temp.drive_id(20),pg_temp.drive_id(4),'owner'),
  (pg_temp.drive_id(10),pg_temp.drive_id(5),'accountant'),
  (pg_temp.drive_id(10),pg_temp.drive_id(6),'member');
insert into public.roles(key,name_en,name_th,base_role,position,org_id) values
  ('custom_0000000000aa','Auditors','ผู้ตรวจสอบ','member',9001,pg_temp.drive_id(10)),
  ('custom_0000000000bb','Other auditors','ผู้ตรวจสอบอื่น','member',9002,pg_temp.drive_id(20));
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.drive_id(10),pg_temp.drive_id(6),'custom_0000000000aa');
select ok((select count(*)=7 and bool_and(relrowsecurity and relforcerowsecurity) from pg_class where oid in
  ('public.drive_folders'::regclass,'public.drive_files'::regclass,'public.drive_file_versions'::regclass,
   'public.drive_shares'::regclass,'public.drive_access_log'::regclass,'public.drive_settings'::regclass,
   'public.drive_purged_objects'::regclass)),
  'all seven drive tables enable and force RLS');

set local role anon;
select throws_ok($$select id from public.drive_files$$,'42501',null,'signed-out callers cannot read drive files');
select throws_ok($$select public.drive_list_files(pg_temp.drive_id(10),null,false,'plan')$$,'42501',null,'signed-out callers cannot search the drive');
reset role;

-- The creator builds a private tree: Contracts / Drafts, each with one file.
select pg_temp.act(2);
set local role authenticated;
insert into public.drive_folders(id,org_id,name,created_by) values(pg_temp.drive_id(100),pg_temp.drive_id(10),'Contracts',pg_temp.drive_id(2));
insert into public.drive_folders(id,org_id,parent_id,name,created_by) values(pg_temp.drive_id(101),pg_temp.drive_id(10),pg_temp.drive_id(100),'Drafts',pg_temp.drive_id(2));
insert into public.drive_folders(id,org_id,name,created_by) values(pg_temp.drive_id(102),pg_temp.drive_id(10),'Ledgers',pg_temp.drive_id(2));
reset role;
select isnt(pg_temp.upload(2,pg_temp.drive_id(100),null,'plan.pdf',300,1000),null,'the server records the creator''s new file with its first version');
insert into public.drive_files(id,org_id,folder_id,name,created_by) values(pg_temp.drive_id(201),pg_temp.drive_id(10),pg_temp.drive_id(101),'draft.txt',pg_temp.drive_id(2));
select pg_temp.upload(2,null,pg_temp.drive_id(201),null,301,10);
select pg_temp.upload(2,null,pg_temp.drive_id(201),null,302,20);
select pg_temp.act(2);
set local role authenticated;
select is((select array_agg(version order by version) from public.drive_file_versions where file_id=pg_temp.drive_id(201)),array[1,2],'versions are numbered by the database');
select throws_ok($$update public.drive_file_versions set size_bytes=1 where id=pg_temp.drive_id(301)$$,'42501',null,'stored versions cannot be rewritten');
select throws_ok($$delete from public.drive_file_versions where id=pg_temp.drive_id(301)$$,'42501',null,'stored versions cannot be deleted');
select throws_ok($$insert into public.drive_file_versions(org_id,file_id,size_bytes,content_type,sha256,created_by) values(pg_temp.drive_id(10),pg_temp.drive_id(201),5,'text/plain',repeat('d',64),pg_temp.drive_id(2))$$,'42501',null,'even the owner cannot record a version without the server');
select throws_ok($$insert into public.drive_files(org_id,folder_id,name,created_by) values(pg_temp.drive_id(10),pg_temp.drive_id(100),'empty.txt',pg_temp.drive_id(2))$$,'42501',null,'a file cannot be recorded without the server');
select throws_ok($$select public.drive_record_upload(pg_temp.drive_id(10),pg_temp.drive_id(2),null,pg_temp.drive_id(201),null,pg_temp.drive_id(397),5,'text/plain',repeat('d',64))$$,'42501',null,'a member cannot call the server''s upload command');
select throws_ok($$insert into public.drive_folders(org_id,name,created_by) values(pg_temp.drive_id(10),'bad/name',pg_temp.drive_id(2))$$,'23514',null,'folder names cannot contain path separators');
reset role;

-- A teammate with no share sees and changes nothing.
select pg_temp.act(3);
set local role authenticated;
select is((select count(*) from public.drive_folders),0::bigint,'unshared folders are hidden from teammates');
select is((select count(*) from public.drive_files),0::bigint,'unshared files are hidden from teammates');
select is((select count(*) from public.drive_file_versions),0::bigint,'unshared versions are hidden from teammates');
select is((select count(*) from public.drive_list_files(pg_temp.drive_id(10),null,false,'plan')),0::bigint,'search does not reveal unshared files');
reset role;
select throws_ok($$select pg_temp.upload(3,pg_temp.drive_id(100),null,'intruder.txt',396,5)$$,'42501',null,'a teammate cannot add a file to an unshared folder');
select throws_ok($$select pg_temp.upload(3,null,pg_temp.drive_id(201),null,396,5)$$,'42501',null,'a teammate cannot add a version to an unshared file');
select pg_temp.act(3);
set local role authenticated;
select throws_ok($$insert into public.drive_folders(org_id,name,created_by) values(pg_temp.drive_id(10),'Forged',pg_temp.drive_id(2))$$,'42501',null,'a folder cannot be created in another member''s name');
select throws_ok($$insert into public.drive_shares(org_id,folder_id,user_id,permission,created_by) values(pg_temp.drive_id(10),pg_temp.drive_id(100),pg_temp.drive_id(3),'owner',pg_temp.drive_id(3))$$,'42501',null,'a teammate cannot grant themselves access');
select throws_ok($$select public.drive_log_access(pg_temp.drive_id(10),null,pg_temp.drive_id(201),'download')$$,'42501',null,'access cannot be logged for an item the caller cannot see');
update public.drive_folders set name='Taken' where id=pg_temp.drive_id(100);
reset role;
select is((select name from public.drive_folders where id=pg_temp.drive_id(100)),'Contracts','a teammate cannot rename an unshared folder');

-- View share: read only, inherited by the subfolder and its files.
select pg_temp.act(2);
set local role authenticated;
insert into public.drive_shares(id,org_id,folder_id,user_id,permission,created_by) values(pg_temp.drive_id(400),pg_temp.drive_id(10),pg_temp.drive_id(100),pg_temp.drive_id(3),'view',pg_temp.drive_id(2));
insert into public.drive_shares(org_id,folder_id,role,permission,created_by) values(pg_temp.drive_id(10),pg_temp.drive_id(102),'accountant','view',pg_temp.drive_id(2));
select throws_ok($$insert into public.drive_shares(org_id,folder_id,user_id,permission,created_by) values(pg_temp.drive_id(10),pg_temp.drive_id(100),pg_temp.drive_id(4),'view',pg_temp.drive_id(2))$$,'23503',null,'a folder cannot be shared with someone outside the workspace');
reset role;
select pg_temp.act(3);
set local role authenticated;
select is((select count(*) from public.drive_folders),2::bigint,'a view share reveals the folder and its subfolder, not other folders');
select is((select count(*) from public.drive_files),2::bigint,'a view share reveals files in the folder and below');
select is((select count(*) from public.drive_file_versions),3::bigint,'a view share reveals the versions');
select is((select count(*) from public.drive_shares),0::bigint,'a viewer cannot see who else has access');
select is((select count(*) from public.drive_folder_path(pg_temp.drive_id(10),pg_temp.drive_id(101))),2::bigint,'the breadcrumb lists the visible ancestors');
select is((select array_agg(name) from public.drive_list_folders(pg_temp.drive_id(10),null,false)),array['Contracts'],'the top level lists the shared folder');
select is((select access from public.drive_list_folders(pg_temp.drive_id(10),pg_temp.drive_id(100),false)),1,'a subfolder inherits view access');
select is((select array_agg(name||':'||access||':'||version) from public.drive_list_files(pg_temp.drive_id(10),pg_temp.drive_id(101),false,null)),array['draft.txt:1:2'],'the file listing carries access and the latest version');
select is(public.drive_access_level(pg_temp.drive_id(10),pg_temp.drive_id(102),null),0,'an unshared folder reports no access');
reset role;
select throws_ok($$select pg_temp.upload(3,pg_temp.drive_id(101),null,'note.txt',396,5)$$,'42501',null,'a viewer cannot add files');
select throws_ok($$select pg_temp.upload(3,null,pg_temp.drive_id(201),null,396,5)$$,'42501',null,'a viewer cannot add versions');
select pg_temp.act(3);
set local role authenticated;
update public.drive_files set trashed_at=now() where id=pg_temp.drive_id(201);
reset role;
select is((select trashed_at from public.drive_files where id=pg_temp.drive_id(201)),null::timestamptz,'a viewer cannot move a file to the trash');

-- Role share: the accountant sees Ledgers only; the teammate does not.
select pg_temp.act(5);
set local role authenticated;
select is((select array_agg(name) from public.drive_folders),array['Ledgers'],'a role share grants the role, and only the shared folder');
select is((select array_agg(name) from public.drive_list_folders(pg_temp.drive_id(10),null,false)),array['Ledgers'],'the accountant finds the shared folder at the top level');
select is(public.drive_access_level(pg_temp.drive_id(10),pg_temp.drive_id(102),null),1,'the role share grants view access');
reset role;

-- Edit share: may add, rename and trash, but not share or change the audit flag.
select pg_temp.act(2);
set local role authenticated;
delete from public.drive_shares where id=pg_temp.drive_id(400);
insert into public.drive_shares(id,org_id,folder_id,user_id,permission,created_by) values(pg_temp.drive_id(401),pg_temp.drive_id(10),pg_temp.drive_id(100),pg_temp.drive_id(3),'edit',pg_temp.drive_id(2));
reset role;
select pg_temp.upload(3,null,pg_temp.drive_id(201),null,303,30);
select pg_temp.act(3);
set local role authenticated;
select is((select max(version) from public.drive_file_versions where file_id=pg_temp.drive_id(201)),3,'an editor adds the next version');
insert into public.drive_folders(id,org_id,parent_id,name,created_by) values(pg_temp.drive_id(103),pg_temp.drive_id(10),pg_temp.drive_id(101),'Signed',pg_temp.drive_id(3));
update public.drive_files set name='draft-v2.txt' where id=pg_temp.drive_id(201);
select is((select name from public.drive_files where id=pg_temp.drive_id(201)),'draft-v2.txt','an editor renames a file');
-- An editor may trash, but not choose since when: the retention sweep trusts that time.
update public.drive_files set trashed_at='2000-01-01' where id=pg_temp.drive_id(201);
update public.drive_folders set trashed_at='2000-01-01' where id=pg_temp.drive_id(103);
select ok((select trashed_at>now()-interval '1 minute' from public.drive_files where id=pg_temp.drive_id(201)),'a member cannot backdate a file''s time in the trash');
select ok((select trashed_at>now()-interval '1 minute' from public.drive_folders where id=pg_temp.drive_id(103)),'a member cannot backdate a folder''s time in the trash');
reset role;
select throws_ok($$select pg_temp.upload(3,null,pg_temp.drive_id(201),null,396,5)$$,'42501',null,'a new version cannot be added to a trashed file');
select throws_ok($$select pg_temp.upload(3,pg_temp.drive_id(103),null,'late.txt',396,5)$$,'42501',null,'a file cannot be added to a trashed folder');
select pg_temp.act(3);
set local role authenticated;
update public.drive_files set trashed_at=null where id=pg_temp.drive_id(201);
update public.drive_folders set trashed_at=null where id=pg_temp.drive_id(103);
select throws_ok($$insert into public.drive_shares(org_id,folder_id,user_id,permission,created_by) values(pg_temp.drive_id(10),pg_temp.drive_id(100),pg_temp.drive_id(5),'view',pg_temp.drive_id(3))$$,'42501',null,'an editor cannot share the folder onward');
select throws_ok($$update public.drive_folders set sensitive=true where id=pg_temp.drive_id(100)$$,'42501',null,'an editor cannot change the sensitive flag');
select throws_ok($$update public.drive_folders set parent_id=null where id=pg_temp.drive_id(101)$$,'42501',null,'folders cannot be moved through a direct update');
select throws_ok($$update public.drive_files set created_by=pg_temp.drive_id(3) where id=pg_temp.drive_id(201)$$,'42501',null,'file ownership cannot be rewritten');
select throws_ok($$update public.drive_files set folder_id=null where id=pg_temp.drive_id(201)$$,'42501',null,'files cannot be moved through a direct update');
select throws_ok($$select public.drive_move_item(pg_temp.drive_id(10),null,pg_temp.drive_id(201),pg_temp.drive_id(103))$$,'42501',null,'an editor cannot move a file');
select is((select array_agg(name order by name) from public.drive_move_targets(pg_temp.drive_id(10))),array['Contracts','Drafts','Signed'],'the move list offers only folders the member can edit');
reset role;

-- Other workspaces are isolated in both directions.
select pg_temp.act(4);
set local role authenticated;
select is((select count(*) from public.drive_folders)+(select count(*) from public.drive_files)+(select count(*) from public.drive_file_versions),0::bigint,'another workspace sees nothing');
select throws_ok($$insert into public.drive_folders(org_id,name,created_by) values(pg_temp.drive_id(10),'Cross',pg_temp.drive_id(4))$$,'42501',null,'another workspace cannot create folders here');
select is(public.drive_usage(pg_temp.drive_id(10)),null::bigint,'another workspace cannot read the storage usage');
reset role;
select throws_ok($$select pg_temp.upload(4,null,null,'cross.txt',399,5)$$,'42501',null,'another workspace cannot add files here');

-- Workspace owners administer every item.
select pg_temp.act(1);
set local role authenticated;
select is((select count(*) from public.drive_folders),4::bigint,'the workspace owner sees every folder');
select is((select count(*) from public.drive_shares),2::bigint,'the workspace owner sees every share');
reset role;

-- Sensitive folders: every access is logged; only owners read the log.
select pg_temp.act(2);
set local role authenticated;
select is(public.drive_log_access(pg_temp.drive_id(10),null,pg_temp.drive_id(201),'download'),false,'ordinary folders are not audited');
update public.drive_folders set sensitive=true where id=pg_temp.drive_id(100);
reset role;
select pg_temp.act(3);
set local role authenticated;
select is(public.drive_log_access(pg_temp.drive_id(10),null,pg_temp.drive_id(201),'download'),true,'a download below a sensitive folder is logged');
select is(public.drive_log_access(pg_temp.drive_id(10),pg_temp.drive_id(101),null,'view'),true,'opening a folder below a sensitive folder is logged');
select is(public.drive_log_access(pg_temp.drive_id(10),null,pg_temp.drive_id(201),'download'),true,'a repeated download is still reported as audited');
reset role;
select pg_temp.upload(3,null,pg_temp.drive_id(201),null,304,1);
select pg_temp.act(3);
set local role authenticated;
select throws_ok($$select public.drive_log_access(pg_temp.drive_id(10),null,pg_temp.drive_id(201),'purge')$$,'22023',null,'a member cannot write a deletion into the log');
select is((select count(*) from public.drive_access_log),0::bigint,'an editor cannot read the access log');
-- The teammate created "Signed" below the sensitive folder and marks it sensitive too.
update public.drive_folders set sensitive=true where id=pg_temp.drive_id(103);
select is(public.drive_log_access(pg_temp.drive_id(10),pg_temp.drive_id(103),null,'view'),true,'a nested sensitive folder is still audited');
select throws_ok($$insert into public.drive_access_log(org_id,folder_id,actor_id,action) values(pg_temp.drive_id(10),pg_temp.drive_id(100),pg_temp.drive_id(2),'download')$$,'42501',null,'log rows cannot be forged');
reset role;
select pg_temp.act(2);
set local role authenticated;
select is((select array_agg(action order by id) from public.drive_access_log where actor_id=pg_temp.drive_id(3) and folder_id=pg_temp.drive_id(100)),array['download','view','upload'],'entries stay in the outermost sensitive folder''s log, one per member, item and action a minute');
select is((select count(*) from public.drive_access_log where actor_id=pg_temp.drive_id(3) and action='upload' and file_id=pg_temp.drive_id(201)),1::bigint,'an upload below a sensitive folder is logged with the version');
select is((select array_agg(action||':'||actor_id order by id) from public.drive_access_log where action like 'sensitive%'),
  array['sensitive_on:'||pg_temp.drive_id(2),'sensitive_on:'||pg_temp.drive_id(3)],'turning logging on is itself recorded');
update public.drive_folders set sensitive=false where id=pg_temp.drive_id(103);
select is((select action from public.drive_access_log where folder_id=pg_temp.drive_id(103) order by id desc limit 1),'sensitive_off','turning logging off is recorded');
select throws_ok($$delete from public.drive_access_log$$,'42501',null,'log rows cannot be deleted');
select throws_ok($$update public.drive_access_log set action='view'$$,'42501',null,'log rows cannot be edited');
reset role;

-- Quota: set by workspace staff, enforced on every stored version.
select pg_temp.act(2);
set local role authenticated;
select throws_ok($$insert into public.drive_settings(org_id,quota_bytes) values(pg_temp.drive_id(10),5000)$$,'42501',null,'a member cannot change the quota');
reset role;
select pg_temp.act(1);
set local role authenticated;
insert into public.drive_settings(org_id,quota_bytes) values(pg_temp.drive_id(10),1101);
reset role;
select throws_ok($$select pg_temp.upload(2,null,pg_temp.drive_id(201),null,395,100)$$,'53100',null,'a version over the workspace quota is refused');
select throws_ok($$select pg_temp.upload(2,pg_temp.drive_id(100),null,'big.pdf',398,100)$$,'53100',null,'a new file over the quota is refused');
select is((select count(*) from public.drive_files where name='big.pdf'),0::bigint,'a refused upload leaves no empty file behind');
select pg_temp.upload(2,null,pg_temp.drive_id(201),null,305,40);
select is((select sum(size_bytes) from public.drive_file_versions),1101::numeric,'uploads up to the quota are accepted');
select pg_temp.act(2);
set local role authenticated;
select is(public.drive_usage(pg_temp.drive_id(10)),1101::bigint,'members see how much storage the workspace uses');
reset role;
-- A full quota is not revealed to other workspaces: they are refused as strangers.
select throws_ok($$select pg_temp.upload(4,null,pg_temp.drive_id(201),null,394,1)$$,'42501',null,'another workspace cannot probe the quota');
select pg_temp.act(2);
set local role authenticated;
-- Nesting stops at 16 levels.
do $$
declare parent uuid:=pg_temp.drive_id(102); child uuid;
begin
  for level in 2..16 loop
    child:=pg_temp.drive_id(500+level);
    insert into public.drive_folders(id,org_id,parent_id,name,created_by) values(child,pg_temp.drive_id(10),parent,'Level '||level,pg_temp.drive_id(2));
    parent:=child;
  end loop;
end $$;
select throws_ok($$insert into public.drive_folders(org_id,parent_id,name,created_by) values(pg_temp.drive_id(10),pg_temp.drive_id(516),'Level 17',pg_temp.drive_id(2))$$,'23514',null,'a seventeenth folder level is refused');

-- Trash hides items from search, including everything below a trashed folder.
select is((select count(*) from public.drive_list_files(pg_temp.drive_id(10),null,false,'DRAFT')),1::bigint,'search matches names case-insensitively');
update public.drive_folders set trashed_at=now() where id=pg_temp.drive_id(101);
select is((select count(*) from public.drive_list_files(pg_temp.drive_id(10),null,false,'draft')),0::bigint,'files below a trashed folder leave search');
update public.drive_folders set trashed_at=null where id=pg_temp.drive_id(101);
update public.drive_files set trashed_at=now() where id=pg_temp.drive_id(201);
select is((select count(*) from public.drive_list_files(pg_temp.drive_id(10),null,false,'draft')),0::bigint,'trashed files leave search');
update public.drive_files set trashed_at=null where id=pg_temp.drive_id(201);
select is((select count(*) from public.drive_list_files(pg_temp.drive_id(10),null,false,'draft')),1::bigint,'restoring brings the file back');
reset role;
-- Storage settings belong to workspace owners and admins.
select pg_temp.act(2);
set local role authenticated;
update public.drive_settings set trash_retention_days=1 where org_id=pg_temp.drive_id(10);
reset role;
select is((select trash_retention_days from public.drive_settings where org_id=pg_temp.drive_id(10)),30,'a member cannot change how long the trash is kept');
select pg_temp.act(1);
set local role authenticated;
update public.drive_settings set quota_bytes=1099511627776,trash_retention_days=7 where org_id=pg_temp.drive_id(10);
reset role;
select is((select trash_retention_days from public.drive_settings where org_id=pg_temp.drive_id(10)),7,'an owner sets the trash retention');

-- Files above 10 MB are accepted; the limit is 1 GB.
select isnt(pg_temp.upload(2,pg_temp.drive_id(102),null,'site-survey.txt',310,11534336),null,'a file above 10 MB is recorded');
select throws_ok($$select pg_temp.upload(2,pg_temp.drive_id(102),null,'huge.txt',393,1073741825)$$,'23514',null,'a file above 1 GB is refused');

-- Custom roles: a share reaches the members who hold the role, in this workspace only.
select pg_temp.act(2);
set local role authenticated;
insert into public.drive_shares(id,org_id,folder_id,role_key,permission,created_by) values(pg_temp.drive_id(402),pg_temp.drive_id(10),pg_temp.drive_id(102),'custom_0000000000aa','view',pg_temp.drive_id(2));
select throws_ok($$insert into public.drive_shares(org_id,folder_id,role_key,permission,created_by) values(pg_temp.drive_id(10),pg_temp.drive_id(100),'custom_0000000000bb','view',pg_temp.drive_id(2))$$,'42501',null,'a custom role of another workspace cannot be given access');
select throws_ok($$insert into public.drive_shares(org_id,folder_id,role_key,user_id,permission,created_by) values(pg_temp.drive_id(10),pg_temp.drive_id(100),'custom_0000000000aa',pg_temp.drive_id(5),'view',pg_temp.drive_id(2))$$,'23514',null,'a share names exactly one member or one role');
reset role;
select pg_temp.act(6);
set local role authenticated;
select is(public.drive_access_level(pg_temp.drive_id(10),pg_temp.drive_id(102),null),1,'a custom role share gives its members access');
select is(public.drive_access_level(pg_temp.drive_id(10),pg_temp.drive_id(100),null),0,'and nothing beyond the shared folder');
reset role;
select pg_temp.act(3);
set local role authenticated;
select is(public.drive_access_level(pg_temp.drive_id(10),pg_temp.drive_id(102),null),0,'members without the custom role get nothing from it');
reset role;
delete from public.user_roles where role_key='custom_0000000000aa';
delete from public.roles where key='custom_0000000000aa';
select is((select count(*) from public.drive_shares where id=pg_temp.drive_id(402)),0::bigint,'deleting a custom role removes its shares');

-- Moving needs owner access on the item and edit access on the destination.
select pg_temp.act(1);
set local role authenticated;
insert into public.drive_folders(id,org_id,name,created_by) values(pg_temp.drive_id(104),pg_temp.drive_id(10),'Board',pg_temp.drive_id(1));
reset role;
select pg_temp.act(2);
set local role authenticated;
select throws_ok($$select public.drive_move_item(pg_temp.drive_id(10),null,pg_temp.drive_id(201),pg_temp.drive_id(104))$$,'42501',null,'an item cannot be moved into a folder the member cannot edit');
select throws_ok($$select public.drive_move_item(pg_temp.drive_id(10),pg_temp.drive_id(100),null,pg_temp.drive_id(101))$$,'23514',null,'a folder cannot move into its own subfolder');
select throws_ok($$select public.drive_move_item(pg_temp.drive_id(10),pg_temp.drive_id(100),null,pg_temp.drive_id(516))$$,'23514',null,'a move cannot nest folders deeper than 16 levels');
select throws_ok($$select public.drive_move_item(pg_temp.drive_id(10),pg_temp.drive_id(100),pg_temp.drive_id(201),pg_temp.drive_id(102))$$,'22023',null,'a move names one folder or one file');
select lives_ok($$select public.drive_move_item(pg_temp.drive_id(10),null,pg_temp.drive_id(201),pg_temp.drive_id(102))$$,'the owner moves a file to another folder');
select is((select folder_id from public.drive_files where id=pg_temp.drive_id(201)),pg_temp.drive_id(102),'the file is in its new folder');
select is((select count(*) from public.drive_access_log where action='move' and folder_id=pg_temp.drive_id(100) and file_id=pg_temp.drive_id(201)),1::bigint,'moving a file out of a sensitive folder is recorded there');
select lives_ok($$select public.drive_move_item(pg_temp.drive_id(10),null,pg_temp.drive_id(201),pg_temp.drive_id(101))$$,'the owner moves the file back');
select is((select count(*) from public.drive_access_log where action='move' and folder_id=pg_temp.drive_id(100) and file_id=pg_temp.drive_id(201)),2::bigint,'moving a file into a sensitive folder is recorded there');
select lives_ok($$select public.drive_move_item(pg_temp.drive_id(10),pg_temp.drive_id(103),null,null)$$,'the owner of the tree moves a subfolder to the top level');
select is((select parent_id from public.drive_folders where id=pg_temp.drive_id(103)),null::uuid,'the folder is at the top level');
reset role;
-- At the top level the folder answers only to its creator again, who may put it back.
select pg_temp.act(3);
set local role authenticated;
select lives_ok($$select public.drive_move_item(pg_temp.drive_id(10),pg_temp.drive_id(103),null,pg_temp.drive_id(101))$$,'the folder''s creator moves it into a folder they can edit');
reset role;

-- Permanent deletion: owners only, from the trash only, and the bytes are queued for removal.
select pg_temp.act(2);
set local role authenticated;
update public.drive_files set trashed_at=now() where id=pg_temp.drive_id(201);
select throws_ok($$select public.drive_purge_item(pg_temp.drive_id(10),pg_temp.drive_id(2),null,pg_temp.drive_id(201))$$,'42501',null,'a member cannot call the server''s delete command');
select throws_ok($$select public.drive_purge_expired()$$,'42501',null,'a member cannot run the retention sweep');
select throws_ok($$select count(*) from public.drive_purged_objects$$,'42501',null,'a member cannot read the clean-up queue');
reset role;
select throws_ok($$select pg_temp.purge(3,null,pg_temp.drive_id(201))$$,'42501',null,'an editor cannot delete a trashed file for good');
select throws_ok($$select pg_temp.purge(2,null,(select id from public.drive_files where name='plan.pdf'))$$,'42501',null,'only trashed items can be deleted for good');
select lives_ok($$select pg_temp.purge(2,null,pg_temp.drive_id(201))$$,'the owner deletes a trashed file for good');
select is((select count(*) from public.drive_files where id=pg_temp.drive_id(201))+(select count(*) from public.drive_file_versions where file_id=pg_temp.drive_id(201)),0::bigint,'the file and its versions are gone');
select is((select array_agg(id order by id) from public.drive_purged_objects),array[pg_temp.drive_id(301),pg_temp.drive_id(302),pg_temp.drive_id(303),pg_temp.drive_id(304),pg_temp.drive_id(305)],'every stored object of the file is queued for removal from disk');
select is((select note||':'||actor_id from public.drive_access_log where action='purge' and folder_id=pg_temp.drive_id(100)),'draft-v2.txt:'||pg_temp.drive_id(2),'a permanent deletion under a sensitive folder is recorded with the file name');
set local role service_role;
select is((select count(*) from public.drive_purged_objects),5::bigint,'the server reads the clean-up queue');
delete from public.drive_purged_objects;
reset role;
select is((select count(*) from public.drive_purged_objects),0::bigint,'the server clears the queue once the bytes are removed');

-- Deleting a folder takes everything inside it, and its access log stays readable to workspace owners.
select pg_temp.act(2);
set local role authenticated;
update public.drive_folders set trashed_at=now() where id=pg_temp.drive_id(100);
reset role;
select lives_ok($$select pg_temp.purge(2,pg_temp.drive_id(100),null)$$,'the owner deletes a trashed folder for good');
select is((select count(*) from public.drive_folders where id in (pg_temp.drive_id(100),pg_temp.drive_id(101),pg_temp.drive_id(103)))+(select count(*) from public.drive_files where name='plan.pdf'),0::bigint,'the folder, its subfolders and their files are gone');
select is((select array_agg(id) from public.drive_purged_objects),array[pg_temp.drive_id(300)],'files inside the folder are queued for removal too');
select is((select count(*) from public.drive_shares where id=pg_temp.drive_id(401)),0::bigint,'shares of the deleted folder are gone');
select pg_temp.act(1);
set local role authenticated;
select is((select count(*) from public.drive_deleted_folder_log(pg_temp.drive_id(10)) where action='purge' and note='Contracts'),1::bigint,'workspace owners still read the log of a deleted sensitive folder');
select ok((select count(*) from public.drive_deleted_folder_log(pg_temp.drive_id(10)) where action='download')>=1,'including what happened in it before');
reset role;
select pg_temp.act(2);
set local role authenticated;
select is((select count(*) from public.drive_deleted_folder_log(pg_temp.drive_id(10))),0::bigint,'members cannot read the log of deleted folders');
reset role;

-- Retention: the sweep deletes what has been in the trash longer than the workspace allows (7 days here).
insert into public.drive_files(id,org_id,folder_id,name,created_by) values
  (pg_temp.drive_id(202),pg_temp.drive_id(10),pg_temp.drive_id(102),'old.txt',pg_temp.drive_id(2)),
  (pg_temp.drive_id(203),pg_temp.drive_id(10),pg_temp.drive_id(102),'recent.txt',pg_temp.drive_id(2));
select pg_temp.upload(2,null,pg_temp.drive_id(202),null,320,5);
select pg_temp.upload(2,null,pg_temp.drive_id(203),null,321,5);
update public.drive_files set trashed_at=now()-interval '8 days' where id=pg_temp.drive_id(202);
update public.drive_files set trashed_at=now()-interval '2 days' where id=pg_temp.drive_id(203);
set local role service_role;
select is(public.drive_purge_expired(),1,'the sweep deletes items past the retention period');
reset role;
select is((select array_agg(name) from public.drive_files where id in (pg_temp.drive_id(202),pg_temp.drive_id(203))),array['recent.txt'],'newer trash is kept');
select ok(exists(select 1 from public.drive_purged_objects where id=pg_temp.drive_id(320)),'the sweep queues the bytes for removal');
update public.drive_settings set trash_retention_days=0 where org_id=pg_temp.drive_id(10);
update public.drive_files set trashed_at=now()-interval '400 days' where id=pg_temp.drive_id(203);
set local role service_role;
select is(public.drive_purge_expired(),0,'a retention of 0 keeps the trash until someone empties it');
reset role;
select pg_temp.act(2);
set local role authenticated;
select is(public.drive_usage(pg_temp.drive_id(10)),11534341::bigint,'usage drops when files are deleted for good');
reset role;
select * from finish();
rollback;
