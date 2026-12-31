export const steps = ["configure","cutoff","post","start","task","submit","review","return","approve","lock"] as const;
export type CloseAction = typeof steps[number];
export type Statement = "trial"|"income"|"position"|"equity"|"carry";
export interface Account {
  code:string; name:string; kind:"asset"|"liability"|"equity"|"income"|"expense";
  opening_satang:string; debit_satang:string; credit_satang:string; balance_satang:string; carry_satang:string;
  ytd_debit_satang:string; ytd_credit_satang:string;
}
const documentKinds=["sales_invoice","vendor_bill","expense_claim","expense_claim_reversal"] as const;
export interface PendingItem {
  id:string;kind:typeof documentKinds[number];number:string;amount_satang:string;day:string;
}
export interface LedgerReport {
  org_id:string; org_name:string; period:string; scope:"gl"; year_end_month:number; year_end:boolean;
  transfer_state:"not_applicable"|"projected"|"posted"|"none"|"unverified";
  year_start:string; period_end:string; status:"open"|"in_review"|"closed"|"final_locked";
  version:string; cycle:number; approvals:number; required:number; reviewed:boolean; prepared_by_me:boolean; approved_by_me:boolean;
  actions:CloseAction[]; blockers:string[]; rows:Account[]; balanced:boolean; pending_documents:number;
  profit_satang:string; monthly_profit_satang:string; retained_satang:string; locked_through:string;
  pending_items:PendingItem[];
  tasks:{key:string;title_th:string;title_en:string;completed:boolean;mine:boolean;assigned:boolean}[];
}

export function amountTHB(n:bigint) {
  const v=n<0n ? -n : n;
  return (n<0n?"−":"")+(v/100n).toLocaleString("en-US")+"."+(v%100n).toString().padStart(2,"0");
}
export const lockPhrase=(period:string)=>"LOCK "+period;
function requireField(ok:unknown): asserts ok {
  if (!ok) throw new Error("Invalid ledger report");
}

export function fiscalDates(period:string, month:number){
  requireField(/^[12]\d{3}-(0[1-9]|1[0-2])$/.test(period) && Number.isInteger(month) && month>=1 && month<=12);
  const [year,m]=period.split("-").map(Number);
  const endYear=year+Number(m>month);
  const date=(y:number,k:number,d:number)=>new Date(Date.UTC(y,k,d)).toISOString().slice(0,10);
  return {start:date(endYear-1,month,1),end:date(endYear,month,0),monthEnd:date(year,m,0),next:date(year,m,1)};
}
const nonempty=(s:unknown)=>typeof s==="string"&&s.trim().length>0;
function satang(s:unknown) {
  requireField(typeof s==="string" && /^-?\d{1,50}$/.test(s));
  return BigInt(s);
}
export function result(rows:Account[],year:boolean){
  return rows.reduce((sum,a)=>a.kind==="income"||a.kind==="expense"
    ? sum+BigInt(year?a.ytd_credit_satang:a.credit_satang)-BigInt(year?a.ytd_debit_satang:a.debit_satang):sum,0n);
}
export function ledgerReport(value:unknown,org:string,period:string):LedgerReport {
  const r=value as LedgerReport;
  requireField(org && r?.org_id===org && r.period===period && r.scope==="gl" && nonempty(r.org_name) && typeof r.version==="string" && /^[a-f0-9]{64}$/.test(r.version));
  const range=fiscalDates(period,r.year_end_month);
  requireField(r.period_end===range.monthEnd && r.year_start===range.start && r.year_end===(range.end===range.monthEnd));
  requireField(["open","in_review","closed","final_locked"].includes(r.status));
  const sealed=r.status==="closed" || r.status==="final_locked";
  requireField(!r.year_end ? r.transfer_state==="not_applicable" :
    sealed ? ["posted","none","unverified"].includes(r.transfer_state) :
      ["projected","none"].includes(r.transfer_state));
  const transfer=r.transfer_state==="posted" || r.transfer_state==="projected";
  requireField([r.approvals,r.required,r.cycle,r.pending_documents].every(v=>Number.isSafeInteger(v)&&v>=0));
  requireField(typeof r.balanced==="boolean" && typeof r.reviewed==="boolean" && typeof r.locked_through==="string");
  requireField(typeof r.prepared_by_me==="boolean" && typeof r.approved_by_me==="boolean");
  requireField(Array.isArray(r.actions) && r.actions.every(a=>steps.includes(a)) && Array.isArray(r.blockers) && r.blockers.every(nonempty));
  requireField(Array.isArray(r.pending_items) && r.pending_items.length<=r.pending_documents &&
    new Set(r.pending_items.map(d=>d.kind+":"+d.id)).size===r.pending_items.length);
  for(const d of r.pending_items){
    requireField(documentKinds.includes(d.kind) && nonempty(d.number) && nonempty(d.id));
    requireField(typeof d.day==="string" && /^\d{4}-\d{2}-\d{2}$/.test(d.day) &&
      d.day>=period+"-01" && d.day<=range.monthEnd && satang(d.amount_satang)>0n);
  }
  requireField(Array.isArray(r.tasks) && r.tasks.every(t=>nonempty(t.key) && nonempty(t.title_th) &&
    [t.completed,t.mine,t.assigned].every(v=>typeof v==="boolean")));
  requireField(Array.isArray(r.rows) && new Set(r.rows.map(a=>a.code)).size===r.rows.length);
  for(const a of r.rows){
    requireField(nonempty(a.code) && nonempty(a.name) && ["asset","liability","equity","income","expense"].includes(a.kind));
    requireField([a.debit_satang,a.credit_satang,a.ytd_debit_satang,a.ytd_credit_satang].every(s=>satang(s)>=0n));
    requireField(satang(a.opening_satang)+satang(a.debit_satang)-satang(a.credit_satang)===satang(a.balance_satang));
    satang(a.carry_satang);
  }
  const retained=r.rows.find(a=>a.code==="3200");
  requireField(satang(r.retained_satang)===BigInt(retained?.carry_satang??"0"));
  for(const a of r.rows){
    const closing=BigInt(a.balance_satang);
    if(r.transfer_state==="none" && (a.kind==="income"||a.kind==="expense"))requireField(closing===0n);
    const carried=transfer&&(a.kind==="income"||a.kind==="expense") ? 0n :
      transfer&&a.code==="3200" ? closing-satang(r.profit_satang) : closing;
    requireField(carried===BigInt(a.carry_satang));
  }
  requireField(result(r.rows,true)===satang(r.profit_satang) && result(r.rows,false)===satang(r.monthly_profit_satang));
  if(r.balanced)requireField(r.rows.reduce((n,a)=>n+BigInt(a.balance_satang),0n)===0n &&
    r.rows.reduce((n,a)=>n+BigInt(a.debit_satang)-BigInt(a.credit_satang),0n)===0n);
  return r;
}
