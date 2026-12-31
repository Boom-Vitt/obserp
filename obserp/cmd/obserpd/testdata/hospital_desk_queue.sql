-- Disposable native QA only. Run in a transaction with fixture.desk_password_hash
-- set locally to a hash for the test login. Times are relative to transaction start.
create function pg_temp.desk_id(n int) returns uuid language sql immutable as $$
  select ('e6130000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into organizations(id,name,slug) values
  (pg_temp.desk_id(1),'Desk fixture A','e613-desk-a'),(pg_temp.desk_id(2),'Desk fixture B','e613-desk-b');
create temporary table desk_people(n int, label text, org int, job text, site text) on commit drop;
insert into desk_people values
  (10,'maker',1,'owner',null),(11,'checker',1,'admin',null),
  (12,'north',1,'pos_clinic_desk','N'),(13,'no-binding',1,'pos_clinic_desk',null),
  (14,'off-duty',1,'pos_clinic_desk','N'),(15,'empty',1,'pos_clinic_desk','E'),
  (16,'south',1,'pos_clinic_desk','S'),(17,'wrong-shift-site',1,'pos_clinic_desk','S'),
  (18,'foreign',2,'pos_clinic_desk','N'),(19,'draft-binding',1,'pos_clinic_desk','N'),
  (50,'ambiguous-shift',1,'pos_clinic_desk','N'),(51,'no-shift',1,'pos_clinic_desk','N');
insert into auth.users(id,email,encrypted_password,email_confirmed_at)
  select pg_temp.desk_id(n),label||'@desk-fixture.invalid',current_setting('fixture.desk_password_hash'),now() from desk_people;
insert into memberships(org_id,user_id,role)
  select pg_temp.desk_id(org),pg_temp.desk_id(n),
    (case when job in ('owner','admin') then job else 'member' end)::role_enum from desk_people;
insert into memberships(org_id,user_id,role) values
  (pg_temp.desk_id(2),pg_temp.desk_id(10),'owner'),(pg_temp.desk_id(2),pg_temp.desk_id(11),'admin');
delete from user_roles using desk_people p where user_id=pg_temp.desk_id(p.n) and p.job='pos_clinic_desk';
insert into user_roles(org_id,user_id,role_key)
  select pg_temp.desk_id(org),pg_temp.desk_id(n),job from desk_people where job='pos_clinic_desk';
-- The owner is also a practitioner (as the demo owner is); the admin holds no clinical role.
insert into user_roles(org_id,user_id,role_key) values (pg_temp.desk_id(1),pg_temp.desk_id(10),'practitioner');
insert into org_sites(org_id,site_code,name)
  select pg_temp.desk_id(org),site,site from (values(1,'N'),(1,'S'),(1,'E'),(2,'N')) s(org,site);
select set_config('request.jwt.claim.sub',pg_temp.desk_id(10)::text,true);
insert into staff_role_bindings(org_id,user_id,role_key,site_codes)
  select pg_temp.desk_id(org),pg_temp.desk_id(n),job,array[site] from desk_people where site is not null;
select set_config('request.jwt.claim.sub',pg_temp.desk_id(11)::text,true);
update staff_role_bindings set active=true,approved_by=auth.uid()
  where org_id in (pg_temp.desk_id(1),pg_temp.desk_id(2)) and user_id<>pg_temp.desk_id(19);
insert into private.hospital_desk_shifts(org_id,user_id,site_code,starts_at,ends_at)
  select pg_temp.desk_id(org),pg_temp.desk_id(n),
    case when n in (13,17) then 'N' else site end,now()-interval '1 hour',now()+interval '2 hours'
  from desk_people where job='pos_clinic_desk' and n not in (14,51);
insert into private.hospital_desk_shifts values
  (pg_temp.desk_id(1),pg_temp.desk_id(14),'N',now()-interval '5 hours',now()-interval '1 hour'),
  (pg_temp.desk_id(1),pg_temp.desk_id(14),'N',now()+interval '2 hours',now()+interval '6 hours'),
  (pg_temp.desk_id(1),pg_temp.desk_id(50),'N',now()-interval '30 minutes',now()+interval '1 hour');

insert into clients(id,org_id,name) select pg_temp.desk_id(20+n),pg_temp.desk_id(n),'Private fixture name' from (values(1),(2)) o(n);
insert into clinic_services(org_id,id,name,slot_minutes)
  select pg_temp.desk_id(n),pg_temp.desk_id(30+n),'Reception',15 from (values(1),(2)) o(n);
insert into clinic_rooms(org_id,id,name,site_code) values
  (pg_temp.desk_id(1),pg_temp.desk_id(41),'Room 1','N'),(pg_temp.desk_id(1),pg_temp.desk_id(42),'Room 2','S'),
  (pg_temp.desk_id(1),pg_temp.desk_id(43),'Legacy room',null),(pg_temp.desk_id(2),pg_temp.desk_id(44),'Foreign room','N');
insert into clinic_appointments(org_id,id,client_id,practitioner_id,room_id,service_id,starts_at,ends_at,status,created_by)
  select pg_temp.desk_id(org),pg_temp.desk_id(n),pg_temp.desk_id(20+org),pg_temp.desk_id(10),
    pg_temp.desk_id(room),pg_temp.desk_id(30+org),now()+delta,now()+delta+interval '10 minutes',status,pg_temp.desk_id(10)
  from (values
    (101,1,41,interval '-1 hour','completed'), (102,1,41,interval '20 minutes','booked'),
    (103,1,42,interval '30 minutes','booked'), (104,1,41,interval '2 hours','booked'),
    (105,1,41,interval '-3 hours','completed'), (106,2,44,interval '10 minutes','booked'),
    (107,1,43,interval '40 minutes','booked')
  ) a(n,org,room,delta,status);
