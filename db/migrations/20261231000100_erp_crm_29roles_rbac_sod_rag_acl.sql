begin;
-- Extend the existing role matrix. Positions follow workspace-defined roles on upgrades.
lock table public.roles in share row exclusive mode;
with catalog(key, name_en, name_th) as (values
  ('crm_manager','CRM manager','ผู้จัดการฝ่ายขายและ CRM'),
  ('contact_center','Contact center','เจ้าหน้าที่ลูกค้าสัมพันธ์'),
  ('longstay_crm','Longstay advisor','ที่ปรึกษาลองสเตย์'),
  ('marketing','Marketing','การตลาด'),
  ('pos_clinic_desk','Clinic front desk','พนักงานต้อนรับคลินิก'),
  ('grp_cfo','Group CFO','ประธานเจ้าหน้าที่ฝ่ายการเงิน'),
  ('acct_manager','Accounting manager','ผู้จัดการฝ่ายบัญชี'),
  ('ar_claims_acct','Accounts receivable and claims','บัญชีลูกหนี้และเคลม'),
  ('ap_accountant','Accounts payable','บัญชีเจ้าหนี้'),
  ('df_specialist','Doctor fee specialist','เจ้าหน้าที่ค่าแพทย์'),
  ('tax_accountant','Tax accountant','นักบัญชีภาษี'),
  ('treasury_asset','Treasury and assets','การเงินและทรัพย์สิน'),
  ('procurement_mgr','Procurement manager','ผู้จัดการจัดซื้อ'),
  ('buyer','Buyer','เจ้าหน้าที่จัดซื้อ'),
  ('drug_store','Pharmacy stores','เจ้าหน้าที่คลังยา'),
  ('production_planner','Production planner','เจ้าหน้าที่วางแผนผลิต'),
  ('dept_manager','Department manager','หัวหน้าแผนก'),
  ('dept_requester','Department requester','ธุรการแผนก'),
  ('cmms_engineer','Maintenance engineer','วิศวกรซ่อมบำรุง'),
  ('project_manager','Project manager','ผู้จัดการโครงการ'),
  ('fleet_helpdesk','Fleet and helpdesk','หัวหน้ายานพาหนะและบริการ'),
  ('hr_manager','HR manager','ผู้จัดการฝ่ายบุคคล'),
  ('payroll_specialist','Payroll specialist','เจ้าหน้าที่เงินเดือน'),
  ('credentialing','Credentialing officer','เจ้าหน้าที่ใบประกอบวิชาชีพ'),
  ('quality_dms','Quality document control','เจ้าหน้าที่ควบคุมเอกสารคุณภาพ'),
  ('internal_audit','Internal auditor','ผู้ตรวจสอบภายใน'),
  ('dpo','Data protection officer','เจ้าหน้าที่คุ้มครองข้อมูลส่วนบุคคล'),
  ('grp_exec','Group executive','ผู้บริหารเครือ'),
  ('site_exec','Site executive','ผู้บริหารสาขา')
)
insert into public.roles(key,name_en,name_th,base_role,position)
select c.key,c.name_en,c.name_th,'member',
  (select max(position) from public.roles)+row_number() over(order by c.key)
from catalog c where not exists(select from public.roles r where r.key=c.key);

with modules(module,label_th) as (values
  ('hospital_finance','บัญชีโรงพยาบาล'),('doctor_fees','ค่าแพทย์'),('mixed_vat','ภาษีมูลค่าเพิ่ม'),
  ('claims','เคลม'),('longstay','ลองสเตย์'),('subscriptions','สมาชิก'),('pharmacy_stock','คลังยา'),
  ('manufacturing','การผลิต'),('cmms','ซ่อมบำรุง'),('fleet','ยานพาหนะ'),('rosters','ตารางเวร'),
  ('credentialing','ใบประกอบวิชาชีพ'),('dms','เอกสารคุณภาพ'),('leave','การลา'),('pos','จุดขาย'),
  ('learn','การเรียนรู้'),('privacy','คุ้มครองข้อมูลส่วนบุคคล')
), actions(action,label_th) as (values ('access','อ่าน'),('create','สร้าง'),('edit','แก้ไข'),('approve','อนุมัติ'),('delete','ลบ'))
insert into public.permissions(key,name_en,name_th)
select module||':'||action,initcap(replace(module,'_',' '))||' · '||action,m.label_th||' · '||a.label_th
from modules m cross join actions a on conflict(key) do nothing;

-- R/C/E/A are view, create, edit and approve. Existing built-ins keep their prior grants.
with matrix(role_key, grants) as (values
  ('crm_manager','crm_inbox:RCEA clients:RCEA deals:RCEA telesale:RCEA quotes:RCEA templates:RCEA reports:R'),
  ('contact_center','crm_inbox:RCE clients:RCE appointments:RCE tickets:RC'),
  ('telesale','telesale:RCE clients:RCE deals:RCE quotes:RC crm_inbox:R'),
  ('sales','clients:RCE deals:RCE quotes:RCE crm_inbox:RC products:R'),
  ('longstay_crm','longstay:RCE subscriptions:RCE clients:RCE quotes:RCE deals:RCE'),
  ('marketing','templates:RCE products:RCE clients:R deals:R reports:R'),
  ('pos_clinic_desk','pos:RCE appointments:RCE clinic:RCE clients:RC'),
  ('grp_cfo','finance:RA hospital_finance:RA expenses:RA doctor_fees:RA mixed_vat:RA claims:RA longstay:RA payroll:RA purchases:RA reports:R audit:R'),
  ('acct_manager','finance:RCEA hospital_finance:RCEA doctor_fees:RA mixed_vat:RA expenses:RA payroll:RA'),
  ('accountant','finance:RCE hospital_finance:RCE reports:R'),
  ('ar_claims_acct','finance:RCE claims:RCE longstay:RCE clients:R'),
  ('ap_accountant','finance:RCE expenses:RCE vendors:R purchases:R'),
  ('df_specialist','doctor_fees:RCE hospital_finance:R'),
  ('tax_accountant','mixed_vat:RCE finance:RCE reports:R'),
  ('treasury_asset','finance:RCEA'),
  ('procurement_mgr','purchases:RCEA vendors:RCEA requisitions:RA products:RCE'),
  ('buyer','purchases:RCE vendors:RCE requisitions:R products:R'),
  ('warehouse','inventory:RCE requisitions:R purchases:R'),
  ('drug_store','pharmacy_stock:RCEA inventory:RCE requisitions:RA'),
  ('production_planner','manufacturing:RCEA inventory:R products:R'),
  ('dept_manager','requisitions:RCEA rosters:RCEA timesheets:RA leave:RA expenses:RA'),
  ('dept_requester','requisitions:RC documents:RC expenses:RC leave:RC tickets:RC'),
  ('cmms_engineer','cmms:RCEA requisitions:RC'),
  ('project_manager','projects:RCEA timesheets:RCEA okrs:RCEA requisitions:RC documents:RCE'),
  ('fleet_helpdesk','fleet:RCEA tickets:RCEA'),
  ('hr_manager','hr:RCEA organization:RCEA leave:RCEA rosters:RA learn:RCEA payroll:RA'),
  ('payroll_specialist','payroll:RCEA rosters:R leave:R'),
  ('credentialing','credentialing:RCEA hr:R'),
  ('quality_dms','dms:RCEA'),
  ('internal_audit','finance:R hospital_finance:R doctor_fees:R mixed_vat:R purchases:R inventory:R expenses:R audit:R'),
  ('dpo','privacy:RCEA'),
  ('grp_exec','dashboard:R reports:R finance:RA requisitions:RA purchases:RA'),
  ('site_exec','dashboard:R reports:R finance:RA requisitions:RA purchases:RA')
), actions(code,action) as (values ('R','access'),('C','create'),('E','edit'),('A','approve'))
insert into public.role_permissions(role_key,permission_key)
select role_key,split_part(spec,':',1)||':'||action from matrix
cross join lateral unnest(string_to_array(grants,' ')) spec
join actions on strpos(split_part(spec,':',2),code)>0
on conflict do nothing;

insert into public.role_permissions(role_key,permission_key)
select r.key,p.key from public.roles r cross join public.permissions p
where r.key in ('owner','admin') and split_part(p.key,':',1) in
 ('hospital_finance','doctor_fees','mixed_vat','claims','longstay','subscriptions','pharmacy_stock',
  'manufacturing','cmms','fleet','rosters','credentialing','dms','leave','pos','learn','privacy')
on conflict do nothing;

create table if not exists public.org_sites (
  org_id uuid not null references public.organizations on delete cascade,
  site_code text not null check(site_code ~ '^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$'),
  name text not null check(length(btrim(name)) between 1 and 120),
  primary key(org_id,site_code)
);
create table if not exists public.hospital_department_catalog (
  org_id uuid not null references public.organizations on delete cascade,
  department_code text not null check(department_code ~ '^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$'),
  name text not null check(length(btrim(name)) between 1 and 120),
  primary key(org_id,department_code)
);
create table if not exists public.staff_role_bindings (
  org_id uuid not null, user_id uuid not null, role_key text not null,
  site_codes text[] not null, department_codes text[] not null default '{}',
  approval_limit_satang bigint not null default 0 check(approval_limit_satang>=0),
  active boolean not null default false,
  requested_by uuid not null default auth.uid(), approved_by uuid,
  primary key(org_id,user_id,role_key),
  foreign key(org_id,user_id,role_key) references public.user_roles on delete cascade,
  foreign key(org_id,requested_by) references public.memberships(org_id,user_id),
  foreign key(org_id,approved_by) references public.memberships(org_id,user_id),
  check(cardinality(site_codes)>0 and array_ndims(site_codes)=1),
  check(active=(approved_by is not null) and requested_by<>approved_by and user_id<>approved_by)
);
create index if not exists staff_bindings_requester on public.staff_role_bindings(org_id,requested_by);
create index if not exists staff_bindings_checker on public.staff_role_bindings(org_id,approved_by);

create table if not exists public.rbac_sod_conflicts (
  first_role text not null references public.roles, second_role text not null references public.roles,
  same_site_only boolean not null, primary key(first_role,second_role), check(first_role<>second_role)
);
create index if not exists sod_second_role on public.rbac_sod_conflicts(second_role);
insert into public.rbac_sod_conflicts values
 ('buyer','warehouse',true),('buyer','drug_store',true),('procurement_mgr','warehouse',true),
 ('procurement_mgr','drug_store',true),('ap_accountant','treasury_asset',false)
on conflict do nothing;

create table if not exists public.department_budgets (
  org_id uuid not null, site_code text not null, department_code text not null,
  fiscal_year integer not null check(fiscal_year between 1900 and 9999),
  budget_satang bigint not null check(budget_satang>=0),
  committed_satang bigint not null default 0 check(committed_satang>=0),
  spent_satang bigint not null default 0 check(spent_satang>=0),
  check(committed_satang<=budget_satang-spent_satang),
  primary key(org_id,site_code,department_code,fiscal_year),
  foreign key(org_id,site_code) references public.org_sites,
  foreign key(org_id,department_code) references public.hospital_department_catalog
);
create index if not exists department_budgets_department on public.department_budgets(org_id,department_code);

-- Source-level ACLs survive re-indexing and apply to every ordinal in both search legs.
create table if not exists public.knowledge_document_acls (
  org_id uuid not null references public.organizations on delete cascade,
  source_kind text not null check(source_kind in ('note','memory','ocr','invoice','quote','purchase_order')),
  source_id uuid not null, visibility text not null check(visibility in ('org_public','module_scoped','department_scoped','owner_private')),
  allowed_modules text[] not null default '{}', site_codes text[] not null default '{}',
  department_codes text[] not null default '{}', owner_user_id uuid,
  primary key(org_id,source_kind,source_id),
  foreign key(org_id,owner_user_id) references public.memberships(org_id,user_id),
  check(visibility<>'module_scoped' or cardinality(allowed_modules)>0),
  check(visibility<>'department_scoped' or cardinality(department_codes)>0),
  check((visibility='owner_private')=(owner_user_id is not null))
);
create index if not exists knowledge_document_acl_owner on public.knowledge_document_acls(org_id,owner_user_id);

create table if not exists public.dms_document_versions (
  org_id uuid not null, document_code text not null check(length(btrim(document_code)) between 1 and 80),
  version integer not null check(version>0), content_sha256 text not null check(content_sha256 ~ '^[a-f0-9]{64}$'),
  author_id uuid not null default auth.uid(), approved_by uuid,
  primary key(org_id,document_code,version),
  foreign key(org_id,author_id) references public.memberships(org_id,user_id),
  foreign key(org_id,approved_by) references public.memberships(org_id,user_id),
  check(author_id<>approved_by)
);
create index if not exists dms_versions_author on public.dms_document_versions(org_id,author_id);
create index if not exists dms_versions_checker on public.dms_document_versions(org_id,approved_by);

-- Authenticated writers may propose a binding or sign an existing proposal. Changes
-- to the scope or limit require a fresh proposal, and only its checker can activate it.
create or replace function private.check_scope_codes() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if coalesce(array_ndims(new.site_codes),1)<>1 or coalesce(array_ndims(new.department_codes),1)<>1
    or exists(select from unnest(new.site_codes) c where not exists
      (select from public.org_sites s where s.org_id=new.org_id and s.site_code=c))
    or exists(select from unnest(new.department_codes) c where not exists
      (select from public.hospital_department_catalog d where d.org_id=new.org_id and d.department_code=c))
  then raise exception 'Unknown site or department' using errcode='23514'; end if;
  if tg_table_name='knowledge_document_acls' then
    if exists(select from unnest(new.allowed_modules) m where not exists
      (select from public.permissions p where p.key=m||':access'))
    then raise exception 'Unknown ACL module' using errcode='23514'; end if;
  end if;
  return new;
end $$;
create or replace trigger check_scope_codes before insert or update on public.staff_role_bindings
for each row execute function private.check_scope_codes();
create or replace trigger check_scope_codes before insert or update on public.knowledge_document_acls
for each row execute function private.check_scope_codes();

create or replace function private.check_binding_signatures() returns trigger
language plpgsql set search_path='' as $$
begin
  if new.active then
    if tg_op='INSERT' or old.active or auth.uid() is distinct from new.approved_by
      or (to_jsonb(old)-'active'-'approved_by')<>(to_jsonb(new)-'active'-'approved_by') then
      raise exception 'Approve an unchanged draft as its independent checker' using errcode='42501';
    end if;
  elsif auth.uid() is distinct from new.requested_by then
    raise exception 'The requester must sign the draft' using errcode='42501';
  end if;
  return new;
end $$;
create or replace trigger check_binding_signatures before insert or update on public.staff_role_bindings
for each row execute function private.check_binding_signatures();

create or replace function private.audit_incompatible_permission(p_key text) returns boolean
language sql immutable set search_path='' as $$
  select split_part(p_key,':',2)<>'access' and split_part(p_key,':',1) in
    ('finance','hospital_finance','doctor_fees','claims','mixed_vat','longstay','subscriptions','expenses',
     'purchases','inventory','vendors','products','requisitions','pharmacy_stock','manufacturing',
     'payroll','hr','rosters','credentialing','leave','timesheets','pos')
$$;

-- A physical update serializes infrequent cross-table role changes. Under a stale
-- repeatable-read/serializable snapshot PostgreSQL reports a retryable write conflict.
create table if not exists private.rbac_sod_write_guard (
  singleton boolean primary key check(singleton)
);
revoke all on private.rbac_sod_write_guard from public,anon,authenticated,service_role;
insert into private.rbac_sod_write_guard values(true) on conflict do nothing;
create or replace function private.serialize_sod_changes() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  update private.rbac_sod_write_guard set singleton=true where singleton;
  return null;
end $$;
do $$ declare t text; begin
  foreach t in array array['user_roles','role_permissions','staff_role_bindings','rbac_sod_conflicts'] loop
    execute format('create or replace trigger serialize_sod_changes before insert or update or delete on public.%I
      for each statement execute function private.serialize_sod_changes()',t);
  end loop;
end $$;

create or replace function private.assert_role_separation(p_org uuid,p_user uuid) returns void
language plpgsql security definer set search_path='' as $$
begin
  if exists(
    select from public.user_roles a join public.rbac_sod_conflicts c on c.first_role=a.role_key
    join public.user_roles b on (b.org_id,b.user_id,b.role_key)=(a.org_id,a.user_id,c.second_role)
    left join public.staff_role_bindings x on (x.org_id,x.user_id,x.role_key)=(a.org_id,a.user_id,a.role_key)
    left join public.staff_role_bindings y on (y.org_id,y.user_id,y.role_key)=(b.org_id,b.user_id,b.role_key)
    where a.org_id=p_org and a.user_id=p_user and
      (not c.same_site_only or x.active is not true or y.active is not true or x.site_codes && y.site_codes)
  ) then raise exception 'Conflicting ERP role assignments' using errcode='23514'; end if;
  if exists(select from public.user_roles where (org_id,user_id,role_key)=(p_org,p_user,'internal_audit'))
    and exists(select from public.user_roles u join public.role_permissions g using(role_key)
      where u.org_id=p_org and u.user_id=p_user and private.audit_incompatible_permission(g.permission_key))
  then raise exception 'An auditor cannot hold a mutating finance, supply or HR grant' using errcode='23514'; end if;
end $$;
create or replace function private.check_assignment_separation() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if tg_op<>'INSERT' then perform private.assert_role_separation(old.org_id,old.user_id); end if;
  if tg_op<>'DELETE' then perform private.assert_role_separation(new.org_id,new.user_id); end if;
  return null;
end $$;
-- Deferrable for atomic installs of mutually exclusive roles with disjoint approved site lists.
do $$ declare t text; begin
  foreach t in array array['user_roles','staff_role_bindings'] loop
    execute format('drop trigger if exists check_assignment_separation on public.%I',t);
    execute format('create constraint trigger check_assignment_separation after insert or update or delete on public.%I
      deferrable initially immediate for each row execute function private.check_assignment_separation()',t);
  end loop;
end $$;
create or replace function private.check_auditor_grant() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if private.audit_incompatible_permission(new.permission_key) and
    (new.role_key='internal_audit' or exists(
      select from public.user_roles u join public.user_roles a using(org_id,user_id)
      where u.role_key=new.role_key and a.role_key='internal_audit'))
  then raise exception 'Auditor write permission prohibited' using errcode='23514'; end if;
  return new;
end $$;
create or replace trigger check_auditor_grant before insert or update on public.role_permissions
for each row execute function private.check_auditor_grant();

-- A single assignment must cover the module, both scope dimensions and the amount.
-- An unbound legacy role can read module-only documents, but authorizes no scoped access or spend.
create or replace function private.erp_scope_allows(p_org uuid,p_modules text[],p_action text,
  p_sites text[],p_departments text[],p_amount bigint default null)
returns boolean language sql stable security definer set search_path='' as $$
  select private.is_org_member(p_org) and exists (
    select from public.user_roles u
    left join public.staff_role_bindings b using(org_id,user_id,role_key)
    join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
    where u.org_id=p_org and u.user_id=(select auth.uid()) and (b.role_key is null or b.active)
      and (cardinality(p_modules)=0 or exists (
        select from unnest(p_modules) m
        join public.role_permissions v on v.role_key=u.role_key and v.permission_key=m||':access'
        join public.role_permissions g on g.role_key=u.role_key and g.permission_key=m||':'||p_action))
      and (cardinality(p_sites)=0 or b.site_codes && p_sites)
      and (cardinality(p_departments)=0 or b.department_codes && p_departments)
      and (p_amount is null or (b.active and p_amount between 0 and b.approval_limit_satang)))
$$;
create or replace function private.knowledge_acl_allows(p_org uuid,p_kind text,p_source uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select private.is_org_member(p_org) and not exists (
    select from public.knowledge_document_acls a
    where (a.org_id,a.source_kind,a.source_id)=(p_org,p_kind,p_source) and not (
      (a.visibility<>'owner_private' or a.owner_user_id=auth.uid()) and
      private.erp_scope_allows(a.org_id,a.allowed_modules,'access',a.site_codes,a.department_codes)))
$$;
-- knowledge_search is SECURITY INVOKER; this predicate filters lexical and vector
-- candidates before ranking, and also protects direct reads and re-index inserts.
drop policy if exists knowledge_document_acl on public.knowledge_chunks;
create policy knowledge_document_acl on public.knowledge_chunks as restrictive for all to authenticated
  using(private.knowledge_acl_allows(org_id,source_kind,source_id))
  with check(private.knowledge_acl_allows(org_id,source_kind,source_id));

-- Explicitly filter both RPC legs as well, including calls by a trusted indexing connection.
create or replace function public.knowledge_search(p_org_id uuid, p_terms text[], p_embedding real[] default null, p_embedding_model text default null, p_limit integer default 24)
returns table(leg text, rank integer, score double precision, chunk_id uuid, source_kind text, source_id uuid, module text,
  ordinal smallint, title text, href text, content text, created_at timestamptz)
language plpgsql stable security invoker set search_path = '' as $$
#variable_conflict use_column
declare
  lim integer := least(greatest(coalesce(p_limit, 24), 1), 50);
  terms text[];
  vector_schema text;
begin
  if p_org_id is null or not private.is_org_member(p_org_id) then return; end if;
  -- Terms are folded like the content (NFKC, lower case), so callers need not pre-normalise.
  select coalesce(array_agg(distinct lower(normalize(t.term, nfkc))), '{}') into terms
    from unnest(coalesce(p_terms, '{}'::text[])) with ordinality t(term, n) where t.n <= 24 and char_length(t.term) between 1 and 64;
  if cardinality(terms) > 0 then
    return query
    with visible as (
      select c.id, c.source_kind, c.source_id, c.module, c.ordinal, c.title, c.href, c.content, c.created_at,
        lower(normalize(c.content, nfkc)) as folded
      from public.knowledge_chunks c where c.org_id = p_org_id
        and private.knowledge_acl_allows(c.org_id,c.source_kind,c.source_id)
    ), total as (select count(*)::double precision as n from visible),
    hits as (
      select v.id, t.term,
        ((char_length(v.folded) - char_length(replace(v.folded, t.term, ''))) / char_length(t.term))::double precision as tf
      from visible v cross join unnest(terms) t(term) where strpos(v.folded, t.term) > 0
    ), df as (select h.term, count(*)::double precision as n from hits h group by h.term),
    scored as (
      select h.id, sum(ln(1 + (total.n - df.n + 0.5) / (df.n + 0.5)) * least(h.tf, 10) * 2.2 / (least(h.tf, 10) + 1.2)) as s
      from hits h join df on df.term = h.term cross join total group by h.id
    )
    select 'lexical'::text, (row_number() over (order by s.s desc, v.id))::integer, s.s, v.id, v.source_kind, v.source_id, v.module,
      v.ordinal, v.title, v.href, v.content, v.created_at
    from scored s join visible v on v.id = s.id
    order by s.s desc, v.id limit lim;
  end if;
  if p_embedding is not null and p_embedding_model is not null and cardinality(p_embedding) between 16 and 4096 then
    select n.nspname into vector_schema from pg_catalog.pg_extension e join pg_catalog.pg_namespace n on n.oid = e.extnamespace where e.extname = 'vector';
    if vector_schema is not null then
      return query execute format($q$
        select 'vector'::text, (row_number() over (order by d.distance, d.id))::integer, 1 - d.distance, d.id, d.source_kind, d.source_id, d.module,
          d.ordinal, d.title, d.href, d.content, d.created_at
        from (
          select c.id, c.source_kind, c.source_id, c.module, c.ordinal, c.title, c.href, c.content, c.created_at,
            (c.embedding::%1$I.vector operator(%1$I.<=>) $1::%1$I.vector)::double precision as distance
          from public.knowledge_chunks c
          where c.org_id = $2 and private.knowledge_acl_allows(c.org_id,c.source_kind,c.source_id)
            and c.embedding_model = $3 and cardinality(c.embedding) = cardinality($1)
        ) d
        where d.distance = d.distance
        order by d.distance, d.id limit $4 $q$, vector_schema)
      using p_embedding, p_org_id, p_embedding_model, lim;
    end if;
  end if;
end $$;

-- Guard the source body in the indexer's candidate RPC even when no ordinal exists.

create or replace function public.knowledge_index_candidates(p_org_id uuid, p_limit integer default 20)
returns table(source_kind text, source_id uuid, source_sha256 text, body text)
language sql stable security invoker set search_path = '' as $$
  with sources as (
    select 'note'::text as kind, n.id, n.updated_at as changed_at from public.knowledge_notes n where n.org_id = p_org_id
    union all select 'memory', m.id, m.updated_at from public.agent_memories m
      where m.org_id = p_org_id and m.agent_id is null and m.user_id = (select auth.uid())
    union all select 'ocr', o.id, o.created_at from public.ocr_documents o where o.org_id = p_org_id
    union all select 'invoice', i.id, i.updated_at from public.invoices i where i.org_id = p_org_id
    union all select 'quote', q.id, q.updated_at from public.quotes q where q.org_id = p_org_id
    union all select 'purchase_order', p.id, p.updated_at from public.purchase_orders p where p.org_id = p_org_id
  ), pending as (
    select s.kind, s.id, s.changed_at from sources s
    where private.is_org_member(p_org_id)
      and private.knowledge_acl_allows(p_org_id,s.kind,s.id)
      and not exists (select 1 from public.knowledge_chunks c where c.org_id = p_org_id and c.source_kind = s.kind and c.source_id = s.id)
    order by s.changed_at desc nulls last, s.id
    limit least(greatest(coalesce(p_limit, 20), 1), 50)
  )
  select p.kind, p.id, encode(sha256(convert_to(k.body, 'UTF8')), 'hex'), k.body
  from pending p cross join lateral private.knowledge_source(p.kind, p.id) k
  where k.org_id = p_org_id and length(btrim(coalesce(k.body, ''))) > 0
  order by p.changed_at desc nulls last, p.id;
$$;
create or replace function private.check_dms_signatures() returns trigger
language plpgsql set search_path='' as $$
begin
  if tg_op='INSERT' then
    perform private.require_module_action(new.org_id,'dms','create');
    if new.author_id is distinct from auth.uid() or new.approved_by is not null then
      raise exception 'Sign the draft as its author' using errcode='42501'; end if;
  elsif old.approved_by is not null or new.approved_by is null or new.approved_by is distinct from auth.uid()
    or new.approved_by=old.author_id or (to_jsonb(old)-'approved_by')<>(to_jsonb(new)-'approved_by') then
    raise exception 'An independent checker must sign the original version' using errcode='42501';
  else
    perform private.require_module_action(new.org_id,'dms','approve');
  end if;
  return new;
end $$;
create or replace trigger guard_module_action before insert or update on public.dms_document_versions
for each row execute function private.check_dms_signatures();

-- Keep the maker's review requirement even if they later change jobs.
alter table public.payroll_runs add column if not exists specialist_review_required boolean not null default false;
create or replace function private.payroll_specialist_reviewer(p_org uuid,p_user uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select exists(select from public.user_roles where org_id=p_org and user_id=p_user
    and role_key in ('hr_manager','acct_manager','grp_cfo'))
$$;
revoke all on function private.payroll_specialist_reviewer(uuid,uuid) from public,anon,authenticated,service_role;
create or replace function private.check_payroll_specialist_review() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if tg_op='INSERT' then
    new.specialist_review_required:=exists(select from public.user_roles
      where (org_id,user_id,role_key)=(new.org_id,new.created_by,'payroll_specialist'));
  else
    new.specialist_review_required:=old.specialist_review_required;
    if old.specialist_review_required and new.created_by is distinct from old.created_by then
      raise exception 'Payroll maker cannot change' using errcode='23514'; end if;
  end if;
  if new.specialist_review_required and new.status in ('approved','posted')
    and (new.approved_by is null or new.approved_by=new.created_by or
      ((tg_op='INSERT' or old.status='draft' or old.approved_by is distinct from new.approved_by)
        and new.approved_by is distinct from auth.uid()) or
      not private.payroll_specialist_reviewer(new.org_id,new.approved_by)) then
    raise exception 'Payroll specialist runs need independent payroll review' using errcode='23514';
  end if;
  return new;
end $$;
create or replace trigger check_payroll_specialist_review before insert or update
on public.payroll_runs for each row execute function private.check_payroll_specialist_review();

-- Permit the designated reviewer through the existing transition RPC for the approval step.
create or replace function public.payroll_transition_run(p_org_id uuid,p_id uuid,p_action text)
returns void language plpgsql security definer set search_path='' as $$
declare run public.payroll_runs; actor uuid:=auth.uid(); actor_email text; current_lock date; entry_id uuid; rec record; line_count integer:=0; debits bigint:=0;
  gross bigint; employer bigint; net bigint; social bigint; withheld bigint; other bigint; label text;
begin
  if not private.payroll_access(p_org_id) then raise exception 'Payroll access required'; end if;
  select * into run from public.payroll_runs where org_id=p_org_id and id=p_id for update;
  if not found then raise exception 'Payroll run unavailable'; end if;
  if p_action='discard' then
    if run.status<>'draft' then raise exception 'Only a draft payroll run can change'; end if;
    delete from public.payroll_runs where org_id=p_org_id and id=p_id;
  elsif coalesce(p_action,'') not in ('approve','reopen','post') then
    raise exception 'Invalid payroll action';
  elsif not private.is_org_finance(p_org_id) and not (
    p_action='approve' and run.specialist_review_required and private.payroll_specialist_reviewer(p_org_id,actor)
    and private.has_module_action(p_org_id,'payroll','approve')) then
    raise exception 'Only owners, admins, and accountants can approve or post payroll';
  elsif p_action='approve' then
    if run.status<>'draft' then raise exception 'Only a draft payroll run can be approved'; end if;
    if not exists(select 1 from public.payroll_payslips where org_id=p_org_id and run_id=p_id) then raise exception 'A payroll run needs at least one payslip'; end if;
    update public.payroll_runs set status='approved',approved_by=actor,approved_at=now() where id=p_id;
  elsif p_action='reopen' then
    if run.status<>'approved' then raise exception 'Only an approved payroll run can return to draft'; end if;
    update public.payroll_runs set status='draft',approved_by=null,approved_at=null where id=p_id;
  else
    if run.status<>'approved' then raise exception 'Only an approved payroll run can be posted'; end if;
    select lock_date into current_lock from public.org_settings where org_id=p_org_id;
    if current_lock is null or not isfinite(current_lock) or run.pay_date>current_lock then raise exception 'Post a journal only into a closed period.'; end if;
    select coalesce(sum(gross_satang),0),coalesce(sum(employer_satang),0),coalesce(sum(net_satang),0) into gross,employer,net
      from public.payroll_payslips where org_id=p_org_id and run_id=p_id;
    select coalesce(sum(private.payroll_satang(l->'amountSatang')) filter(where l->>'code'='social_security'),0),
           coalesce(sum(private.payroll_satang(l->'amountSatang')) filter(where l->>'code'='withholding_tax'),0),
           coalesce(sum(private.payroll_satang(l->'amountSatang')) filter(where l->>'code'='other'),0)
      into social,withheld,other
      from public.payroll_payslips p cross join lateral jsonb_array_elements(p.lines) l
      where p.org_id=p_org_id and p.run_id=p_id and l->>'type'='deduction';
    insert into public.gl_accounts(org_id,code,name_th,name_en,kind) values
      (p_org_id,'2140','ภาษีหัก ณ ที่จ่ายค้างจ่าย','Withholding payable','liability'),
      (p_org_id,'2150','เงินเดือนค้างจ่าย','Salaries payable','liability'),
      (p_org_id,'2160','เงินสมทบประกันสังคมค้างจ่าย','Social security payable','liability'),
      (p_org_id,'2170','เงินหักจากพนักงานค้างจ่าย','Payroll deductions payable','liability'),
      (p_org_id,'6110','เงินเดือนและค่าจ้าง','Salaries and wages','expense'),
      (p_org_id,'6120','เงินสมทบประกันสังคมส่วนนายจ้าง','Employer social security contribution','expense')
      on conflict(org_id,code) do nothing;
    label:=case when run.kind='adjustment' then 'Payroll adjustment ' else 'Payroll ' end||to_char(run.period_month,'YYYY-MM');
    insert into public.journal_entries(org_id,entry_date,memo,created_by,source_payroll_run_id)
      values(p_org_id,run.pay_date,label,actor,p_id) returning id into entry_id;
    -- Debits are positive. An adjustment may carry negative amounts, which swap sides.
    for rec in select v.code,v.amount from (values('6110',gross),('6120',employer),('2140',-withheld),('2150',-net),('2160',-(employer+social)),('2170',-other)) v(code,amount) where v.amount<>0 order by v.code loop
      line_count:=line_count+1;
      debits:=debits+greatest(rec.amount,0);
      insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
        values(p_org_id,entry_id,line_count,rec.code,greatest(rec.amount,0),greatest(-rec.amount,0));
    end loop;
    if line_count<2 then raise exception 'This payroll run has nothing to post'; end if;
    update public.payroll_runs set status='posted',posted_at=now() where id=p_id;
    select nullif(lower(btrim(u.email)),'') into actor_email from auth.users u where u.id=actor;
    insert into public.audit_log(org_id,actor_id,actor_email,entity,entity_id,action,summary,meta)
      values(p_org_id,actor,actor_email,'journal',entry_id,'journal_draft_posted',
        'Posted '||lower(label)||' as a draft journal. This is not signed statutory books and not a ภ.พ.30 or e-Tax filing.',
        jsonb_build_object('entryId',entry_id::text,'entryDate',run.pay_date::text,'debitSatang',debits,'lineCount',line_count,
          'kind','operational_journal','filing',false,'source','payroll_run','period',to_char(run.period_month,'YYYY-MM')));
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,actor,'payroll_run',p_id,case p_action when 'approve' then 'approved' when 'reopen' then 'reopened' when 'post' then 'posted' else 'discarded' end,'Changed a payroll run status');
end;
$$;

-- Reserves funds atomically. The row constraint also protects trusted postings against overspend.
create or replace function public.reserve_department_budget(p_org uuid,p_site text,p_department text,p_year integer,p_amount bigint)
returns bigint language plpgsql security definer set search_path='' as $$
declare reserved bigint;
begin
  if not private.workspace_sso_allowed(p_org) or not private.session_assurance_allowed()
    or p_amount is null or p_amount<=0 or not private.erp_scope_allows(p_org,'{requisitions}','approve',
      array[p_site],array[p_department],p_amount) then
    raise exception 'Approval limit or scope exceeded' using errcode='42501';
  end if;
  update public.department_budgets set committed_satang=committed_satang+p_amount
    where (org_id,site_code,department_code,fiscal_year)=(p_org,p_site,p_department,p_year)
    and p_amount<=budget_satang-spent_satang-committed_satang returning committed_satang into reserved;
  if not found then raise exception 'Insufficient department budget' using errcode='23514'; end if;
  return reserved;
end $$;
revoke all on function public.reserve_department_budget(uuid,text,text,integer,bigint) from public,anon,service_role;
grant execute on function public.reserve_department_budget(uuid,text,text,integer,bigint) to authenticated;

do $$ declare t text; begin
  foreach t in array array['org_sites','hospital_department_catalog','staff_role_bindings','rbac_sod_conflicts',
                            'department_budgets','knowledge_document_acls','dms_document_versions'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('grant select on public.%I to authenticated',t);
    execute format('drop policy if exists guardrail_session on public.%I',t);
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated
      using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))',t);
    if t<>'rbac_sod_conflicts' then
      execute format('drop policy if exists workspace_sso_session on public.%I',t);
      execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated
        using (private.workspace_sso_allowed(org_id)) with check (private.workspace_sso_allowed(org_id))',t);
    end if;
  end loop;
  foreach t in array array['org_sites','hospital_department_catalog','staff_role_bindings','knowledge_document_acls'] loop
    execute format('drop policy if exists staff_manage on public.%I',t);
    execute format('create policy staff_manage on public.%I for all to authenticated
      using(private.is_org_staff(org_id)) with check(private.is_org_staff(org_id))',t);
  end loop;
  foreach t in array array['org_sites','hospital_department_catalog'] loop
    execute format('drop policy if exists member_read on public.%I',t);
    execute format('create policy member_read on public.%I for select to authenticated using(private.is_org_member(org_id))',t);
    execute format('grant insert,update(name) on public.%I to authenticated',t);
  end loop;
end $$;
grant insert,update(site_codes,department_codes,approval_limit_satang,active,requested_by,approved_by)
  on public.staff_role_bindings to authenticated;
drop policy if exists own_binding on public.staff_role_bindings;
create policy own_binding on public.staff_role_bindings for select to authenticated using(user_id=(select auth.uid()) and private.is_org_member(org_id));

grant insert,update(visibility,allowed_modules,site_codes,department_codes,owner_user_id) on public.knowledge_document_acls to authenticated;
drop policy if exists catalog_read on public.rbac_sod_conflicts;
create policy catalog_read on public.rbac_sod_conflicts for select to authenticated using(true);

drop policy if exists budget_read on public.department_budgets;
create policy budget_read on public.department_budgets for select to authenticated using(private.is_org_staff(org_id)
  or private.erp_scope_allows(org_id,'{finance,requisitions}','access',array[site_code],array[department_code]));
drop policy if exists budget_admin on public.department_budgets;
create policy budget_admin on public.department_budgets for all to authenticated
  using(private.is_org_staff(org_id) and private.has_module_action(org_id,'finance','approve'))
  with check(private.is_org_staff(org_id) and private.has_module_action(org_id,'finance','approve'));
grant insert(org_id,site_code,department_code,fiscal_year,budget_satang),update(budget_satang) on public.department_budgets to authenticated;

drop policy if exists dms_read on public.dms_document_versions;
create policy dms_read on public.dms_document_versions for select to authenticated using(private.has_module_action(org_id,'dms','access'));
drop policy if exists dms_draft on public.dms_document_versions;
create policy dms_draft on public.dms_document_versions for insert to authenticated with check(private.has_module_action(org_id,'dms','create'));
drop policy if exists dms_approve on public.dms_document_versions;
create policy dms_approve on public.dms_document_versions for update to authenticated
  using(private.has_module_action(org_id,'dms','approve')) with check(private.has_module_action(org_id,'dms','approve'));
grant insert(org_id,document_code,version,content_sha256),update(approved_by) on public.dms_document_versions to authenticated;

insert into private.guardrail_table_rules(schema_name,table_name,access_kind,read_modules,write_modules,reason)
select 'public',t,'shared','{}','{}',reason from (values
 ('org_sites','Workspace branch directory; staff administer codes'),
 ('hospital_department_catalog','Workspace cost-center directory; staff administer codes'),
 ('staff_role_bindings','Member reads own scope; two staff signatures activate assignments'),
 ('rbac_sod_conflicts','Global read-only conflict catalog'),
 ('department_budgets','Finance and requisitions share scoped budget gates'),
 ('knowledge_document_acls','Staff administer source restrictions shared by every indexing and retrieval path')
) v(t,reason) on conflict do nothing;

insert into private.guardrail_table_rules values
  ('public','dms_document_versions','module','{dms}','{dms}','Controlled document version signatures')
on conflict do nothing;
do $$ declare op text; suffix text; begin
  foreach op in array array['select','insert','update','delete'] loop
    suffix:=case when op='select' then 'read' else op end;
    execute format('drop policy if exists guardrail_module_%I on public.dms_document_versions',suffix);
    execute format('create policy guardrail_module_%s on public.dms_document_versions as restrictive for %s to authenticated %s %s',
      suffix,op,case when op<>'insert' then 'using(private.has_any_module(org_id,''{dms}''::text[]))' else '' end,
      case when op in ('insert','update') then 'with check(private.has_any_module(org_id,''{dms}''::text[]))' else '' end);
  end loop;
end $$;
drop policy if exists module_view on public.dms_document_versions;
create policy module_view on public.dms_document_versions as restrictive for select to authenticated
  using(private.has_module_action(org_id,'dms','access'));

revoke all on function private.check_scope_codes(),private.check_binding_signatures(),private.audit_incompatible_permission(text),
  private.serialize_sod_changes(),private.assert_role_separation(uuid,uuid),private.check_assignment_separation(),
  private.check_auditor_grant(),private.check_dms_signatures(),private.check_payroll_specialist_review(),
  private.erp_scope_allows(uuid,text[],text,text[],text[],bigint),private.knowledge_acl_allows(uuid,text,uuid)
  from public,anon,authenticated,service_role;
grant execute on function private.erp_scope_allows(uuid,text[],text,text[],text[],bigint),private.knowledge_acl_allows(uuid,text,uuid) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select t,c,classification,case classification when 'internal' then 'metadata' else 'unverified' end,
  classification<>'internal'
from (values
  ('org_sites','internal','{org_id,site_code,name}'),
  ('hospital_department_catalog','internal','{org_id,department_code,name}'),
  ('staff_role_bindings','internal','{org_id,role_key,active}'),
  ('staff_role_bindings','personal','{user_id,site_codes,department_codes,approval_limit_satang,requested_by,approved_by}'),
  ('rbac_sod_conflicts','internal','{first_role,second_role,same_site_only}'),
  ('payroll_runs','internal','{specialist_review_required}'),
  ('department_budgets','internal','{org_id,site_code,department_code,fiscal_year,budget_satang,committed_satang,spent_satang}'),
  ('knowledge_document_acls','internal','{org_id,source_kind,source_id,visibility,allowed_modules,site_codes,department_codes}'),
  ('knowledge_document_acls','personal','{owner_user_id}'),
  ('dms_document_versions','internal','{org_id,document_code,version,content_sha256}'),
  ('dms_document_versions','personal','{author_id,approved_by}')
) v(t,classification,cols) cross join lateral unnest(cols::text[]) c on conflict do nothing;

commit;
