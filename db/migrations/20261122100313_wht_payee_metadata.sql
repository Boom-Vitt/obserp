alter table public.vendors
  add column tax_title text check (char_length(tax_title) between 1 and 60),
  add column tax_first_name text check (char_length(tax_first_name) between 1 and 100),
  add column tax_middle_name text check (char_length(tax_middle_name) between 1 and 100),
  add column tax_last_name text check (char_length(tax_last_name) between 1 and 100),
  add column branch_code text check (branch_code ~ '^[0-9]{5}$');

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'vendors',column_name,'personal','unverified',true
from unnest(array['tax_title','tax_first_name','tax_middle_name','tax_last_name','branch_code']) as column_name
on conflict do nothing;
