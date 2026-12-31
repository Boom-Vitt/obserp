// The demo's three hospital central stores (CENTRAL central supply, MEDSUP medical supplies, PHARM central pharmacy)
// belong to head office 00000 (commander ruling 2026-12-07). Since 20261231094300 a stock row follows its warehouse's
// branch, and a warehouse with no branch is shown only to owner and admin. Sets the branch only where none is set yet,
// so a re-run or a store an administrator already placed is left alone. Run it after the stock part creates the stores.
export const after = ["org", "supply"]

export const STORES = ["CENTRAL", "MEDSUP", "PHARM"]

export async function seed(ctx) {
  await ctx.sql(`update public.warehouses set home_branch = '00000'
    where org_id = $1 and code in (select jsonb_array_elements_text($2::jsonb)) and home_branch is null
      and exists (select 1 from public.org_branches where org_id = $1 and branch_code = '00000');`, [ctx.orgId, STORES])
  return ctx.json(`select json_object_agg(code, coalesce(home_branch, 'none') order by code) from public.warehouses
    where org_id = $1 and code in (select jsonb_array_elements_text($2::jsonb))`, [ctx.orgId, STORES])
}
