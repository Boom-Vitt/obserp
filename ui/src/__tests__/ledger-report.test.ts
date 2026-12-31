import { expect,it } from "vitest";
import { amountTHB, fiscalDates, ledgerReport, lockPhrase } from "../components/finance/ledger-report";

const line=(code:string,kind:string,n:number)=>({
  code,name:code,kind,opening_satang:"0",balance_satang:String(n),
  debit_satang:String(Math.max(n,0)),credit_satang:String(Math.max(-n,0)),
  ytd_debit_satang:String(Math.max(n,0)),ytd_credit_satang:String(Math.max(-n,0)),
  carry_satang:String(code==="3200"?-711:kind==="asset"?711:0),
});
const base={
  org_id:"org",org_name:"Synthetic",scope:"gl",period:"2024-02",period_end:"2024-02-29",year_start:"2023-03-01",
  year_end:true,transfer_state:"projected",year_end_month:2,balanced:true,profit_satang:"711",monthly_profit_satang:"711",retained_satang:"-711",
  status:"open",version:"a".repeat(64),prepared_by_me:false,approved_by_me:false,actions:["submit"],reviewed:false,approvals:0,required:1,cycle:1,locked_through:"",
  blockers:[],pending_documents:0,pending_items:[],tasks:[],rows:[line("1000","asset",711),line("3200","equity",0),line("4000","income",-1000),line("5000","expense",289)]
};
it("handles non-calendar years, leap February and exact signed satang",()=>{
 expect(fiscalDates("2024-02",2)).toEqual({start:"2023-03-01",end:"2024-02-29",monthEnd:"2024-02-29",next:"2024-03-01"});
 expect(fiscalDates("2026-07",6).end).toBe("2027-06-30");
 expect(fiscalDates("2026-01",12).start).toBe("2026-01-01");
 expect(()=>fiscalDates("2026-13",12)).toThrow();
 expect(amountTHB(-900719925474099345n)).toBe("−9,007,199,254,740,993.45");
 expect(lockPhrase("2026-12")).toContain("2026-12");
});
it("refuses mismatched or stale books and invalid arithmetic",()=>{
 const read=(change:object)=>ledgerReport({...base,...change},"org","2024-02");
 expect(read({}).profit_satang).toBe("711");
 for(const change of [{transfer_state:"none"},{transfer_state:null},{transfer_state:"posted"},{org_id:"other"},{scope:"erp"},{period:"2024-03"},{version:""},{prepared_by_me:null},{retained_satang:"-710"},{rows:[{...base.rows[0],carry_satang:"0"},...base.rows.slice(1)]},{period_end:"2024-02-28"},{year_start:"2024-01-01"},
  {year_end_month:3},{profit_satang:"700"},{monthly_profit_satang:"7.11"},{rows:[...base.rows,base.rows[0]]},
  {rows:[{...base.rows[0],opening_satang:"-90"},...base.rows.slice(1)]}]){
  expect(()=>read(change)).toThrow();
 }
});
