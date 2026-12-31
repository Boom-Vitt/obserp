-- Supporting indexes for standalone auth.users foreign keys in 20261112100000_okr_kpi.sql,
-- which merged concurrently with 20261112163100_foreign_key_indexes_followup.sql.
create index if not exists kpi_readings_recorded_by_fk_idx on public.kpi_readings (recorded_by);
create index if not exists kpis_created_by_fk_idx on public.kpis (created_by);
create index if not exists kpis_owner_fk_idx on public.kpis (owner);
create index if not exists okr_check_ins_recorded_by_fk_idx on public.okr_check_ins (recorded_by);
create index if not exists okr_key_results_created_by_fk_idx on public.okr_key_results (created_by);
create index if not exists okr_objectives_created_by_fk_idx on public.okr_objectives (created_by);
create index if not exists okr_objectives_owner_fk_idx on public.okr_objectives (owner);
