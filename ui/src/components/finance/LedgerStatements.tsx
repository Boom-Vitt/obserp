import { createPortal, flushSync } from "react-dom";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { amountTHB as fmt, fiscalDates, type Account, type LedgerReport, type Statement } from "./ledger-report";
import { measure, printCurrent } from "./CommercialDocument";

type Label=(th:string,en:string)=>string;
export const statementLabels: Record<Statement,[string,string]> = {
  trial:["งบทดลอง","Trial balance"], income:["งบกำไรขาดทุน","Profit and loss"],
  position:["งบแสดงฐานะการเงิน","Financial position"], equity:["การเปลี่ยนแปลงส่วนของเจ้าของ","Equity movements"],
  carry:["ตรวจยอดยกไป","Carry-forward"],
};
type Row = [string,...bigint[]];
export type Sheet = {title:string; labels:string[]; rows:Row[]; totals:Row[]};
const sum=(rows:Account[],value:(a:Account)=>bigint)=>rows.reduce((n,a)=>n+value(a),0n);
const plus=(n:bigint)=>n>0n?n:0n;
export function statement(r:LedgerReport,kind:Statement,t:Label):Sheet {
  const title=t(...statementLabels[kind]), all=r.rows;
  const opening=(a:Account)=>BigInt(a.opening_satang), closing=(a:Account)=>BigInt(a.balance_satang);
  const debit=(a:Account)=>BigInt(a.debit_satang),credit=(a:Account)=>BigInt(a.credit_satang);
  const pnl=(a:Account)=>a.kind==="income"||a.kind==="expense";
  const name=(a:Account)=>a.code+" · "+a.name;
  const total=t("รวม","Total"), account=t("รหัสและชื่อบัญชี","Account");
  const before=t("ยกมา","Opening"),after=t("สิ้นเดือน","Month end");
  const month=t("เดือนนี้","Month"),year=t("สะสมปีบัญชี","Fiscal YTD");
  const result=t("กำไร (ขาดทุน)","Profit (loss)");
  if(kind==="income"){
    const income=all.filter(a=>a.kind==="income"),expense=all.filter(a=>a.kind==="expense");
    const period=(a:Account)=>credit(a)-debit(a), ytd=(a:Account)=>BigInt(a.ytd_credit_satang)-BigInt(a.ytd_debit_satang);
    const section=(label:string,rows:Account[],sign:bigint):Row[]=>[
      ...rows.map((a):Row=>[name(a),sign*period(a),sign*ytd(a)]),
      [label,sign*sum(rows,period),sign*sum(rows,ytd)],
    ];
    return {title,labels:[account,month,year],
      rows:[...section(t("รวมรายได้","Revenue"),income,1n),...section(t("รวมค่าใช้จ่าย","Expenses"),expense,-1n)],
      totals:[[result,BigInt(r.monthly_profit_satang),BigInt(r.profit_satang)]]};
  }
  if(kind==="position"){
    const assets=all.filter(a=>a.kind==="asset"), liabilities=all.filter(a=>a.kind==="liability"), equity=all.filter(a=>a.kind==="equity");
    const section=(label:string,rows:Account[],sign:bigint):Row[]=>[
      ...rows.map((a):Row=>[name(a),sign*closing(a)]),[label,sign*sum(rows,closing)]];
    const pending=-sum(all.filter(pnl),closing);
    return {title,labels:[account,t("ณ วันสิ้นงวด","As of period end")],
      rows:[...section(t("รวมสินทรัพย์","Assets"),assets,1n),...section(t("รวมหนี้สิน","Liabilities"),liabilities,-1n),
        ...section(t("รวมทุนก่อนผลดำเนินงาน","Equity before result"),equity,-1n),
        [t("ผลดำเนินงานรอโอน","Untransferred result"),pending]],
      totals:[[t("รวมหนี้สินและส่วนของเจ้าของ","Liabilities and equity"),pending-sum(liabilities,closing)-sum(equity,closing)]]};
  }
  if(kind==="equity"){
    const rows=all.filter(a=>a.kind==="equity"||pnl(a));
    const movement=(label:string,items:Account[]):Row=>[label,-sum(items,opening),sum(items,a=>credit(a)-debit(a)),-sum(items,closing)];
    return {title,labels:[account,before,month,after],rows:[
      ...rows.filter(a=>a.kind==="equity").map(a=>movement(name(a),[a])),movement(t("ผลดำเนินงานรอโอน","Untransferred result"),rows.filter(pnl))],
      totals:[movement(total,rows)]};
  }
  const dr=t("เดบิต","Debit"),cr=t("เครดิต","Credit");
  if(kind==="carry"){
    const carry=(a:Account)=>BigInt(a.carry_satang);
    return {title,labels:[account,after,t("ผลต่างปิดปี","Year-end change"),dr,cr],
      rows:all.map(a=>[name(a),closing(a),carry(a)-closing(a),plus(carry(a)),plus(-carry(a))]),
      totals:[[total,sum(all,closing),sum(all,a=>carry(a)-closing(a)),sum(all,a=>plus(carry(a))),sum(all,a=>plus(-carry(a)))]]};
  }
  return {title,labels:[account,before,dr,cr,t("ปลายงวด เดบิต","End DR"),t("ปลายงวด เครดิต","End CR")],
    rows:all.map(a=>[name(a),opening(a),debit(a),credit(a),plus(closing(a)),plus(-closing(a))]),
    totals:[[total,sum(all,opening),sum(all,debit),sum(all,credit),sum(all,a=>plus(closing(a))),sum(all,a=>plus(-closing(a)))]]};
}

function SheetRows({rows}:{rows:Row[]}) {
  return <>{rows.map(([label,...amounts],i)=><tr key={i}><th scope="row">{label}</th>
    {amounts.map((n,k)=><td key={k}>{fmt(n)}</td>)}</tr>)}</>;
}
function Paper({r,s,t,start=0,end=s.rows.length,folio}:{r:LedgerReport;s:Sheet;t:Label;start?:number;end?:number;folio?:string}){
  const cut=r.status==="closed"||r.status==="final_locked";
  const carry=s.title===t(...statementLabels.carry);
  const basis=carry?(cut?t("ยอดยกไปหลังปิด","Closed carry-forward"):t("ประมาณการยอดยกไป","Projected carry-forward"))+
    " "+fiscalDates(r.period,r.year_end_month).next:t("ตัวเลขก่อนโอนปิดปี","Pre-transfer figures");
  return <article className="doc-paper gl-paper">
    <table className="doc-table gl-table">
      <colgroup>{s.labels.map(label=><col key={label}/>)}</colgroup>
      <thead>
        <tr><td colSpan={s.labels.length}>
          <small>{r.org_name} · {t("บัญชีแยกประเภทองค์กร","Company GL")} · THB</small>
          <h2>{s.title}</h2>
          <p>{t("งวด","Period")} {r.period}-01 – {r.period_end} · {t("ต้นปีบัญชี","Fiscal start")} {r.year_start}</p>
          <p>{cut?t("ปิดงวดแล้ว","Closed"):t("ก่อนปิดงวด","Open period")} · {basis} · {t("รายงานภายใน ไม่ใช่งบสำหรับยื่น","Internal working statement only")}</p>
          {r.transfer_state==="unverified"&&<strong>{t("งวดเดิมไม่มีหลักฐานยืนยันยอดโอนเข้ากำไรสะสม","Historical transfer to retained earnings is unverified")}</strong>}
          {!r.balanced && <strong>{t("ยอดไม่สมดุล","Unbalanced")}</strong>}
        </td></tr>
        <tr>{s.labels.map(label=><th scope="col" key={label}>{label}</th>)}</tr>
      </thead>
      <tbody><SheetRows rows={s.rows.slice(start,end)}/></tbody>
      {end===s.rows.length && <tbody className="gl-totals"><SheetRows rows={s.totals}/></tbody>}
    </table>
    <footer className="doc-folio">{t("ยอดแบบมีเครื่องหมายในงบทดลองและยอดยกไป ใช้เดบิตบวก เครดิตลบ","Signed trial and carry balances use debit + and credit −")}
      {folio && <strong>{folio}</strong>}</footer>
  </article>;
}

export function StatementPrint({r,s,t,read,close,stale}:{r:LedgerReport;s:Sheet;t:Label;read:(signal:AbortSignal)=>Promise<LedgerReport>;close:()=>void;stale:()=>void}){
  const modal=useRef<HTMLDialogElement>(null);
  const pending=useRef<AbortController|null>(null);
  const [pages,setPages]=useState<number[]>(),[notice,setNotice]=useState("");
  useLayoutEffect(()=>{
    const el=modal.current!;
    el.showModal();
    return ()=>{pending.current?.abort();el.close()};
  },[]);
  useEffect(()=>{
    const finish=()=>setPages(undefined);
    window.addEventListener("afterprint",finish);
    return ()=>window.removeEventListener("afterprint",finish);
  },[]);
  async function print(){
    if(pending.current)return;
    const request=new AbortController();
    pending.current=request;
    setPages(undefined);
    setNotice(t("กำลังตรวจสอบยอดอีกครั้ง…","Checking current balances…"));
    try {
      const current=await read(request.signal);
      if(request.signal.aborted)return;
      if(current.version!==r.version || current.status!==r.status || current.transfer_state!==r.transfer_state || current.org_name!==r.org_name || JSON.stringify(current.rows)!==JSON.stringify(r.rows)){
        stale();return;
      }
      await document.fonts.ready;
      if(request.signal.aborted || !modal.current?.open)return;
      flushSync(()=>setPages([]));
      try {
        const cuts=measure();
        flushSync(()=>setPages(cuts));
        printCurrent();
      } catch {
        setPages(undefined);
        setNotice(t("ไม่สามารถจัดหน้าหรือเปิดหน้าต่างพิมพ์ได้","Could not paginate or open the print dialog."));
        return;
      }
      setNotice(t("หากไม่มีหน้าต่างพิมพ์ ให้ใช้เบราว์เซอร์ที่รองรับ","If no dialog appears, use a browser that supports printing."));
    } catch {
      if(!request.signal.aborted)stale();
    } finally { pending.current=null; }
  }
  return createPortal(<>
    <dialog ref={modal} className="doc-window" aria-label={s.title} onCancel={close}>
      <div className="doc-bar"><button className="cl-btn" onClick={close}>{t("ปิด","Close")}</button>
        <button className="cl-btn cl-btn-primary" onClick={()=>void print()}>{t("พิมพ์ / บันทึก PDF","Print / Save PDF")}</button></div>
      {notice && <p role="status">{notice}</p>}
      <div className="gl-scroll"><Paper r={r} s={s} t={t}/></div>
    </dialog>
    {pages && <div id="obserp-print" data-ready={!!pages.length} aria-hidden="true">
      {pages.length ? pages.map((end,i)=><Paper key={i} r={r} s={s} t={t} start={pages[i-1]??0} end={end} folio={(i+1)+" / "+pages.length}/>) : <Paper r={r} s={s} t={t}/>}
    </div>}
  </>,document.body);
}
