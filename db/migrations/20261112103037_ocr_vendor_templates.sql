-- Personal vendor-name corrections never copy transaction-specific values.
create table public.ocr_vendor_templates (
  org_id uuid not null references public.organizations(id) on delete cascade,
  created_by uuid not null references auth.users(id) on delete cascade,
  vendor_key text not null check (length(btrim(vendor_key)) between 1 and 200),
  vendor text not null check (length(btrim(vendor)) between 1 and 200),
  primary key (org_id,created_by,vendor_key)
);
create index ocr_vendor_templates_author_idx on public.ocr_vendor_templates(created_by);
alter table public.ocr_vendor_templates enable row level security;
alter table public.ocr_vendor_templates force row level security;
revoke all on public.ocr_vendor_templates from public,anon,authenticated,service_role;
grant select,insert,update on public.ocr_vendor_templates to authenticated;
create policy own_templates on public.ocr_vendor_templates for all to authenticated
  using (created_by=(select auth.uid()) and private.is_org_member(org_id))
  with check (created_by=(select auth.uid()) and private.is_org_member(org_id));
comment on table public.ocr_vendor_templates is 'Personal workspace-scoped exact OCR vendor-name aliases. Suggestions require human review. No amounts, dates or document references are reused.';
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('ocr_vendor_templates','org_id','internal','unverified',true),
  ('ocr_vendor_templates','created_by','personal','unverified',true),
  ('ocr_vendor_templates','vendor_key','personal','unverified',true),
  ('ocr_vendor_templates','vendor','personal','unverified',true);
