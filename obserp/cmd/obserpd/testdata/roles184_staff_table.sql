-- Item 184 staff table fixture: 10 owner, 11 a plain member, 12 a plain member colleague, 13 dept_manager.
-- Project 20 is the owner's and carries a ticket the member reported (21) and one the colleague reported (22);
-- project 23 is the colleague's alone; project 24 is the owner's with a task assigned to the member (25). Notes 30/31 and calendar entries 40/41 are the member's and the colleague's;
-- 50 is the member's own chat section.
update private.authentication_policy set totp_required=false where singleton;
create function pg_temp.rid(n int) returns uuid language sql immutable as $$
  select ('c1840000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values (pg_temp.rid(1),'Roles 184 staff table','roles184-staff-table');
insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.rid(n),'roles184st'||n||'@synthetic.invalid',now() from generate_series(10,13) n;
insert into public.memberships(org_id,user_id,role) select pg_temp.rid(1),pg_temp.rid(n),
  (case n when 10 then 'owner' else 'member' end)::public.role_enum from generate_series(10,13) n;
insert into public.user_roles(org_id,user_id,role_key) values (pg_temp.rid(1),pg_temp.rid(13),'dept_manager')
on conflict do nothing;
insert into public.projects(id,org_id,name,owner) values
  (pg_temp.rid(20),pg_temp.rid(1),'Owner project',pg_temp.rid(10)),
  (pg_temp.rid(23),pg_temp.rid(1),'Colleague project',pg_temp.rid(12)),
  (pg_temp.rid(24),pg_temp.rid(1),'Assigned project',pg_temp.rid(10));
insert into public.project_tasks(id,org_id,project_id,title,assignee) values
  (pg_temp.rid(25),pg_temp.rid(1),pg_temp.rid(24),'MEMBER-TASK',pg_temp.rid(11));
insert into public.tickets(id,org_id,project_id,title,reporter) values
  (pg_temp.rid(21),pg_temp.rid(1),pg_temp.rid(20),'MEMBER-TICKET',pg_temp.rid(11)),
  (pg_temp.rid(22),pg_temp.rid(1),pg_temp.rid(20),'COLLEAGUE-TICKET',pg_temp.rid(12));
insert into public.knowledge_notes(id,org_id,slug,title,body,author_id,updated_by) values
  (pg_temp.rid(30),pg_temp.rid(1),'member-note','MEMBER-NOTE','',pg_temp.rid(11),pg_temp.rid(11)),
  (pg_temp.rid(31),pg_temp.rid(1),'colleague-note','COLLEAGUE-NOTE','',pg_temp.rid(12),pg_temp.rid(12));
insert into public.activities(id,org_id,type,body,owner) values
  (pg_temp.rid(40),pg_temp.rid(1),'meeting','MEMBER-ENTRY',pg_temp.rid(11)),
  (pg_temp.rid(41),pg_temp.rid(1),'meeting','COLLEAGUE-ENTRY',pg_temp.rid(12));
insert into public.chat_sections(id,org_id,user_id,name) values (pg_temp.rid(50),pg_temp.rid(1),pg_temp.rid(11),'Member section');
