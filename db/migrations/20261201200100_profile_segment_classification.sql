-- The signup segment column arrived after the privacy sweep; classify it like its sibling profile fields.
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('profiles','segment','personal','unverified',true) on conflict do nothing;
