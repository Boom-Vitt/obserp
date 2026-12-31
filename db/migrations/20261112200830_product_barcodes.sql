alter table public.products add column barcode text
  constraint products_barcode_check check (
    barcode is null or (
      barcode = btrim(barcode) and length(barcode) between 1 and 200
      and barcode collate "C" !~ '[^ -~]'
    )
  );

create unique index products_org_barcode_key
  on public.products(org_id, barcode) where barcode is not null;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values ('products','barcode','internal','unverified',true);
