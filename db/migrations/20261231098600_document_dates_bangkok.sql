-- A document is dated by the Bangkok calendar. The app's database session runs in UTC, so `current_date` dated
-- everything written between 00:00 and 07:00 in Thailand as the day before.
alter table public.invoices alter column issue_date set default ((now() at time zone 'Asia/Bangkok')::date);
alter table public.quotes alter column issue_date set default ((now() at time zone 'Asia/Bangkok')::date);
alter table public.purchase_orders alter column order_date set default ((now() at time zone 'Asia/Bangkok')::date);
alter table public.costs alter column incurred_on set default ((now() at time zone 'Asia/Bangkok')::date);
alter table public.time_entries alter column work_date set default ((now() at time zone 'Asia/Bangkok')::date);
