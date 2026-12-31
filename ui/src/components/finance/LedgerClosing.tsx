import { useEffect, useRef, useState } from "react";
import { fetchJSON, HttpError } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { bangkokToday } from "../../lib/invoiceStatus";
import { amountTHB, fiscalDates, ledgerReport, lockPhrase, type CloseAction, type LedgerReport, type Statement, type PendingItem } from "./ledger-report";
import { statement, statementLabels, StatementPrint } from "./LedgerStatements";
import "./closing.css";

const endpoint="/api/v2/finance/close";
const labels: Record<CloseAction,[string,string]>={
  cutoff:["ปิดรับรายการถึงสิ้นงวด","Set posting cutoff"],post:["ลงบัญชีเอกสาร","Post document"],
  configure:["บันทึกเดือนสิ้นปี","Save fiscal year end"], start:["เริ่มรายการตรวจ","Start checklist"],
  task:["ปรับสถานะรายการตรวจ","Update check"],submit:["ส่งตรวจ","Submit for review"],
  review:["ยืนยันการตรวจ","Confirm review"],return:["ส่งกลับแก้ไข","Return for changes"],
  approve:["อนุมัติปิดงวด","Approve close"],lock:["ล็อกถาวร","Final lock"],
};
const documentLabels:Record<PendingItem["kind"],[string,string]>={
  sales_invoice:["ใบแจ้งหนี้ขาย","Sales invoice"], vendor_bill:["ใบเรียกเก็บเงินผู้ขาย","Vendor bill"],
  expense_claim:["ใบเบิกค่าใช้จ่าย","Expense claim"], expense_claim_reversal:["ใบเบิกค่าใช้จ่าย · กลับรายการ","Expense claim reversal"],
};
const issues:Record<string,[string,string]>={
  future:["งวดยังไม่สิ้นสุดตามเวลาประเทศไทย","This period has not ended in Bangkok"],
  earlier:["มีงวดก่อนหน้าที่ยังไม่ปิดหรือมีเอกสารค้างลงบัญชีจากงวดก่อน","Check earlier open periods or unposted documents from previous months"],
  pending:["มีเอกสารค้างลงบัญชี","Documents pending posting"],
  checklist:["รายการตรวจยังไม่ครบ","Finish the checklist"],
  unbalanced:["เดบิตและเครดิตยังไม่เท่ากัน","Debits and credits differ"],
  prior_year:["ตรวจยอดค้างปิดจากปีก่อน","Check prior-year closing"],
  legacy_lock:["ตรวจวันล็อกบัญชีเดิม","Check the existing lock date"],
  legacy_claim:["ใบเบิกเก่าไม่ทราบวันที่กลับรายการ ให้ฝ่ายบัญชีตรวจหลักฐานก่อนปิดงวด","An older expense claim has a missing reversal date. Ask finance to check the records before closing."],
  changed:["ยอดเปลี่ยน กรุณาตรวจใหม่","Amounts changed. Review again."],
  approvals:["จำนวนผู้อนุมัติที่ไม่ใช่ผู้จัดทำยังไม่พอ โปรดตรวจสิทธิ์ผู้ร่วมงานจริงตามนโยบายองค์กร","Not enough eligible approvers other than the preparer. Check your team’s approval permissions."],
  already_posted:["มีรายการโอนปิดปีแล้ว","Year-end entry already posted"],
  retained_account:["ตรวจบัญชี 3200 กำไรสะสม","Check retained earnings account 3200"],
};
const civil=(s:string)=>s.split("-").reverse().join("/");
const previousMonth=()=>{
  const [y,m]=bangkokToday().split("-").map(Number);
  return new Date(Date.UTC(y,m-2,1)).toISOString().slice(0,7);
};
type Intent={action:CloseAction;task_key?:string;completed?:boolean;year_end_month?:number;document_id?:string;document_kind?:PendingItem["kind"]};
export default function LedgerClosing({org,manage}:{org:string;manage:boolean}){
  const [period,setPeriod]=useState(previousMonth);
  const [revision,setRevision]=useState(0);
  const [busy,setBusy]=useState(false);
  const {locale}=useI18n();
  const t=(th:string,en:string)=>locale==="th"?th:en;
  return <section className="cl-close gl-close">
    <div className="gl-head">
      <div><small>{t("บัญชีแยกประเภทองค์กร · THB","Company general ledger · THB")}</small>
      <h1 className="cl-page-title" data-testid="page-title">{t("ปิดงบบัญชีองค์กร","Company close")}</h1></div>
      <label>{t("งวดบัญชี","Period")} <input className="cl-input" data-testid="gl-period" type="month"
        min="1900-01" max="2999-12" disabled={busy} value={period} onChange={e=>setPeriod(e.target.value)}/></label>
      <button className="cl-btn" disabled={busy} onClick={()=>setRevision(n=>n+1)}>{t("โหลดใหม่","Reload")}</button>
    </div>
    <p className="cl-page-sub">{t("ใช้สมุดบัญชีองค์กรเท่านั้น การล็อกไม่เปลี่ยนสถานะสมุดปฏิบัติการ","Only the company ledger is affected. Operational books have separate locks.")}</p>
    {/^(19\d\d|2\d{3})-(0[1-9]|1[0-2])$/.test(period) ?
      <Period key={period+":"+revision} period={period} org={org} manage={manage} onBusy={setBusy}/> :
      <p role="alert">{t("เลือกเดือนและปี","Select a month and year")}</p>}
  </section>;
}
function Period({period,org,manage,onBusy}:{period:string;org:string;manage:boolean;onBusy:(v:boolean)=>void}){
  const {locale}=useI18n();
  const t=(th:string,en:string)=>locale==="th"?th:en;
  const [r,setReport]=useState<LedgerReport>();
  const [issue,setIssue]=useState<number>();
  const [busy,setBusy]=useState(false);
  const [month,setMonth]=useState(0);
  const [intent,setIntent]=useState<Intent>();
  const [posted,setPosted]=useState<PendingItem>();
  const [note,setNote]=useState("");
  const [phrase,setPhrase]=useState("");
  const [tab,setTab]=useState<Statement>("trial");
  const [printing,setPrinting]=useState(false);
  const pending=useRef<AbortController|null>(null);
  const read=async(signal:AbortSignal)=>ledgerReport(await fetchJSON(endpoint+"?period="+period,{signal,cache:"no-store"}),org,period);
  useEffect(()=>{
    const task=new AbortController();
    read(task.signal).then(data=>{if(!task.signal.aborted)setReport(data)}).catch(e=>{
      if(!task.signal.aborted)setIssue(e instanceof HttpError?e.status:0);
    });
    return ()=>{task.abort();pending.current?.abort()};
  },[period,org]);
  if(issue!==undefined)return <p role="alert">{issue===403||issue===401 ?
    t("คุณไม่มีสิทธิ์ดูงบองค์กร","Access to the company ledger was denied.") :
    issue===409?t("ข้อมูลงวดเปลี่ยน โปรดโหลดใหม่ก่อนดำเนินการ","Period changed. Reload before acting.") :
    issue===422?t("ยังไม่ผ่านเงื่อนไข โปรดโหลดใหม่และตรวจรายการ","Check the period requirements and reload.") :
      t("ยังยืนยันสถานะและยอดไม่ได้ โปรดโหลดใหม่ก่อนทำรายการ","Amounts or status could not be confirmed. Reload before acting.")}</p>;
  if(!r)return <p role="status">{t("กำลังตรวจยอดบัญชี…","Checking balances…")}</p>;
  const closed=r.status==="closed"||r.status==="final_locked";
  const endMonth=month||r.year_end_month;
  const proposed=endMonth!==r.year_end_month;
  const allowed=(action:CloseAction)=>{
    if(proposed&&action!=="configure")return false;
    if(!r.actions.includes(action) || r.status==="final_locked")return false;
    if(r.blockers.includes("legacy_claim") && (action==="submit"||action==="review"||action==="approve"))return false;
    if(closed)return action==="lock" && r.transfer_state!=="unverified" && !r.blockers.length;
    if(action==="lock")return false;
    if(action==="review"||action==="approve"||action==="return")
      return r.status==="in_review" && !r.prepared_by_me && (action!=="approve" || (!r.approved_by_me && r.balanced));
    return r.status==="open" && (action!=="submit"||r.balanced);
  };
  const dates=fiscalDates(period,endMonth);
  const monthName=(m:number)=>new Intl.DateTimeFormat(locale==="th"?"th-TH":"en",{month:"long",timeZone:"UTC"}).format(Date.UTC(2024,m-1,1));
  const states={open:t("เปิดงวด","Open"),in_review:t("อยู่ระหว่างตรวจ","In review"),closed:t("ปิดงวดแล้ว","Closed"),final_locked:t("ล็อกถาวร","Final lock")};
  const matchesIntent=(item:PendingItem)=>item.id===intent?.document_id && item.kind===intent.document_kind;
  const selected=r.pending_items.find(matchesIntent);
  const postLabel=(item:PendingItem)=>item.kind==="expense_claim_reversal"?t("กลับรายการ","Reverse posting"):t(...labels.post);
  const actionLabel=selected?postLabel(selected):intent&&t(...labels[intent.action]);
  const documentTitle=(item:PendingItem)=>[
    t(...documentLabels[item.kind]),
    item.number,civil(item.day),amountTHB(BigInt(item.amount_satang))+" THB",
  ].join(" · ");
  const invalid=!intent || !allowed(intent.action) || (intent.action==="return"&&!note.trim()) ||
    (intent.action==="post"&&!selected) || (intent.action==="lock"&&phrase!==lockPhrase(period));
  function select(next?:Intent){setPosted(undefined);setIntent(next);setNote("");setPhrase("")}
  async function confirm(){
    if(!intent||!r||invalid||pending.current)return;
    const task=new AbortController();
    pending.current=task;setBusy(true);onBusy(true);
    try{
      const result=await fetchJSON(endpoint,{method:"POST",signal:task.signal,cache:"no-store",
        body:JSON.stringify({period,version:r.version,...intent,...(note.trim()?{note:note.trim()}:{})})});
      if(task.signal.aborted)return;
      const next=ledgerReport(result,org,period);
      if(selected&&(next.version===r.version||next.pending_items.some(matchesIntent)))throw new Error("Unconfirmed posting");
      setReport(next);
      setMonth(0);select();setPosted(selected);
    }catch(e){if(!task.signal.aborted){setReport(undefined);setIssue(e instanceof HttpError?e.status:0)}}
    finally{pending.current=null;if(!task.signal.aborted){setBusy(false);onBusy(false)}}
  }
  const report=statement(r,tab,t);
  const historical=r.transfer_state==="unverified";
  const carryBlocked=historical || r.blockers.some(key=>["prior_year","retained_account","already_posted"].includes(key));
  const uncertain=carryBlocked&&tab==="carry";
  const choice=(action:CloseAction)=>allowed(action)&&<button key={action} className="cl-btn" disabled={busy||!!intent}
    data-testid={"gl-"+action} onClick={()=>select({action})}>{t(...labels[action])}</button>;
  return <>
    <div className="gl-metrics cl-card">
      <div><small>{t("สถานะ","Status")}</small><strong>{states[r.status]}</strong>
        <span>{t("ล็อกถึง","Locked through")} {r.locked_through?civil(r.locked_through):"—"}</span></div>
      <div><small>{t("งบทดลอง","Trial balance")}</small><strong>{r.balanced?t("สมดุล","Balanced"):t("ไม่สมดุล","Unbalanced")}</strong>
        <span>{t("เอกสารค้าง","Pending")} {r.pending_documents}</span></div>
      <div><small>{t("กำไร (ขาดทุน) เดือนนี้","Monthly profit (loss)")}</small><strong>{amountTHB(BigInt(r.monthly_profit_satang))}</strong></div>
      <div><small>{t("สะสมปีบัญชี","Fiscal YTD")}</small><strong>{amountTHB(BigInt(r.profit_satang))}</strong>
        <span>{civil(r.year_start)} – {civil(r.period_end)}</span></div>
    </div>
    <section className="cl-card gl-stack">
      <div className="gl-head">
        <strong>{r.org_name} · {t("สิ้นปีบัญชี","Year end")} {monthName(r.year_end_month)}</strong>
        {allowed("configure")&&<><label>{t("เดือนสิ้นปี","Last month")} <select className="cl-input" value={endMonth}
          disabled={busy||!!intent} onChange={e=>setMonth(Number(e.target.value))}>
          {Array.from({length:12},(_,i)=><option key={i} value={i+1}>{monthName(i+1)}</option>)}
        </select></label><button className="cl-btn" disabled={busy||!!intent||endMonth===r.year_end_month}
          onClick={()=>select({action:"configure",year_end_month:endMonth})}>{t(...labels.configure)}</button></>}
      </div>
      <p>{endMonth!==r.year_end_month?t("เสนอรอบใหม่","Proposed dates"):t("รอบปีบัญชี","Financial year")} {civil(dates.start)} – {civil(dates.end)}</p>
      {allowed("configure")&&<small>{t("การตั้งค่านี้ใช้ในระบบเท่านั้น การเปลี่ยนรอบปีตามกฎหมายอาจต้องขออนุญาตแยกต่างหาก","Internal setting only. An official change may require separate authorization.")}</small>}
      {proposed && <p role="status">{t("บันทึกหรือเลือกเดือนเดิมก่อนทำรายการ ยอดยังอิงรอบเดิม","Save or revert the proposal before acting. Figures use the current year end.")}</p>}
      {historical && <p className="cl-close-note" role="alert">{t("เปิดประวัติเดิม ไม่พบหลักฐานยืนยันยอดโอนเข้ากำไรสะสม โปรดตรวจสอบก่อนใช้ยอดยกไป","Historical period. Transfer to retained earnings is unverified. Check before carrying forward.")}</p>}
      {!proposed&&!carryBlocked&&r.year_end&&<p className="cl-close-note">{r.transfer_state==="none"?t("ไม่มียอดรายได้หรือค่าใช้จ่ายคงเหลือที่ต้องโอน","No remaining revenue or expense balances to transfer"):closed?t("ตรวจผลโอนสิ้นปี","Year-end transfer"):t("แผนโอนรายได้และค่าใช้จ่ายสิ้นปี","Proposed year-end transfer")} ·
        {r.transfer_state==="none"?t(" กำไรสะสม 3200"," Retained earnings 3200"):t(" กำไรสะสม 3200 หลังโอน"," Retained earnings 3200 after transfer")} {amountTHB(-BigInt(r.retained_satang))} · {t("ยกไป","Carry to")} {civil(dates.next)}</p>}
    </section>
    <section className="cl-card gl-stack">
      <div className="gl-head"><strong>{t("ตรวจยอดก่อนโอนปิดปี","Review pre-transfer figures")}</strong>
        <button className="cl-btn" disabled={busy||!!intent||proposed||uncertain||!r.rows.length} onClick={()=>setPrinting(true)}>{t("ดูแบบพิมพ์","Print preview")}</button></div>
      <div className="gl-tools">{(Object.keys(statementLabels) as Statement[]).map(key=>
        <button className="cl-btn" key={key} aria-pressed={key===tab} data-testid={"gl-tab-"+key} onClick={()=>setTab(key)}>{t(...statementLabels[key])}</button>)}</div>
      <p className="cl-page-sub">{t("รายงานภายใน ไม่ใช่งบสำหรับยื่น · หน่วยบาท","Internal working statement only · THB")} · {civil(r.period_end)}</p>
      {uncertain?<p role="alert">{t("ข้อมูลไม่ครบ ยังยืนยันยอดยกไปไม่ได้ โปรดตรวจเงื่อนไขปิดปีก่อน","Incomplete data. Resolve year-end requirements before relying on carry-forward balances.")}</p>:r.rows.length?<div className="gl-scroll" tabIndex={0} role="region" aria-label={report.title}><table className="gl-grid cl-table">
        <thead><tr>{report.labels.map(label=><th key={label} scope="col">{label}</th>)}</tr></thead>
        <tbody>{report.rows.map(([name,...values],i)=><tr key={i}><th scope="row">{name}</th>
          {values.map((n,j)=><td key={j}>{amountTHB(n)}</td>)}</tr>)}</tbody>
        <tfoot>{report.totals.map(([name,...values])=><tr key={name}><th scope="row">{name}</th>
          {values.map((n,j)=><td key={j}>{amountTHB(n)}</td>)}</tr>)}</tfoot>
      </table></div>:<p>{t("ยังไม่มีบัญชีในงวดนี้","No accounts in this period.")}</p>}
      {(tab==="trial"||tab==="carry")&&<small>{t("ยอดยกมาและผลต่างแบบมีเครื่องหมาย เดบิตเป็นบวก เครดิตเป็นลบ","Signed opening balances and changes use debit +, credit −.")}</small>}
      {tab==="carry"&&!uncertain&&<small>{closed?t("ยอดหลังปิด","Closed balances"):t("ประมาณการหลังปิด","Projected after close")} · {civil(fiscalDates(period,r.year_end_month).next)}</small>}
    </section>
    <section className="cl-card gl-stack">
      <strong>{t("รายการตรวจและการอนุมัติ","Checks and approval")} · {r.approvals} / {r.required}</strong>
      {r.status!=="final_locked" && <p className="cl-close-note">{t(
        "สถานะ “จ่ายแล้ว” บนใบเบิกไม่ตัดเงินสดหรือเงินฝากธนาคารอัตโนมัติ ก่อนล็อกงวดให้เทียบหลักฐานการจ่ายกับสมุดรายวัน แล้วลงรายการล้างค่าใช้จ่ายค้างจ่ายเฉพาะที่ยังไม่ได้ลง",
        "Marking a claim as paid does not automatically reduce cash or bank balances. Before locking the period, compare payment evidence with the journal. Post the entry clearing the accrual only if it is missing.",
      )}</p>}
      <p>{r.reviewed?t("ตรวจแล้ว","Reviewed"):t("ยังไม่ยืนยันการตรวจ","Not reviewed")} · {t("รอบ","Cycle")} {r.cycle}</p>
      {r.status==="open" && <p>{t("ผู้จัดทำตรวจหรืออนุมัติงานตัวเองไม่ได้ ต้องมีผู้อนุมัติคนอื่นตามนโยบายองค์กร","Preparers cannot review or approve their own work. Another authorized approver is required.")}</p>}
      {manage&&r.blockers.includes("approvals")&&<a href="/acl">{t("ตรวจสิทธิ์ผู้ใช้ (ACL)","Check user permissions (ACL)")}</a>}
      {r.prepared_by_me&&r.status==="in_review"&&<p>{t("คุณเป็นผู้ส่งตรวจ ต้องให้ผู้มีสิทธิ์คนอื่นตรวจและอนุมัติ","Another authorized person must review and approve your submission.")}</p>}
      {r.approved_by_me&&<p>{t("คุณอนุมัติแล้ว","You have approved this period.")}</p>}
      {r.tasks.map(task=><div key={task.key} className="gl-head">
        <span>{task.completed?"✓ ":"○ "}{locale==="th"?task.title_th:task.title_en||task.title_th}</span>
        {allowed("task") && (!task.assigned||task.mine) ?
          <button className="cl-btn" disabled={busy||!!intent} onClick={()=>select({action:"task",task_key:task.key,completed:!task.completed})}>
            {task.completed?t("ยกเลิกเครื่องหมาย","Uncheck"):t("ทำเสร็จแล้ว","Mark done")}</button>:
          task.assigned&&!task.mine?<small>{t("มอบหมายให้ผู้อื่น","Assigned to another person")}</small>:null}
      </div>)}
      {allowed("cutoff") && <p>{t("ต้องปิดรับรายการเพื่อให้ลงบัญชีเอกสารค้างได้ ขั้นตอนนี้ยังไม่อนุมัติงบ","Set a cutoff to post pending documents. This does not approve the close.")}</p>}
      {posted && <p role="status">{posted.kind==="expense_claim_reversal"?t("กลับรายการแล้ว","Posting reversed"):t("ลงบัญชีแล้ว","Posted")} · {documentTitle(posted)}</p>}
      {allowed("post") && r.pending_items.map((item,i)=><div className="gl-head" key={item.kind+":"+item.id}>
        <span>{documentTitle(item)}</span>
        <button className="cl-btn" disabled={busy||!!intent} data-testid={"gl-post-"+i}
          onClick={()=>select({action:"post",document_id:item.id,document_kind:item.kind})}>{postLabel(item)}</button>
      </div>)}
      {!!r.blockers.length && <ul className="cl-close-note">{r.blockers.map((b,i)=><li key={i}>{issues[b]?t(...issues[b]):t("ตรวจเงื่อนไขกับผู้ดูแลบัญชี","Check requirements with finance")}</li>)}</ul>}
      <div className="gl-tools">{(["start","cutoff","submit","review","return","approve","lock"] as CloseAction[]).map(choice)}</div>
      {intent && <section className="cl-close-note gl-stack" role="group" aria-labelledby="gl-confirm-title">
        <strong id="gl-confirm-title">{actionLabel} · {r.org_name} · {period}</strong>
        {intent.action==="configure"&&<p>{civil(dates.start)} – {civil(dates.end)}</p>}
        {intent.action==="cutoff"&&<p>{t("งดรับรายการใหม่หรือแก้ไขย้อนหลังถึง","Block new and backdated changes through")} {civil(r.period_end)} ·
          {t(" เพื่อให้ลงบัญชีเอกสารค้าง ยังไม่อนุมัติงบหรือทำการล็อกถาวร"," This enables pending postings, without approval or final locking.")}</p>}
        {intent.action==="post"&&selected&&<p>{documentTitle(selected)} ·
          {selected.kind==="expense_claim_reversal"
            ? t(" เมื่อยืนยัน ระบบจะกลับรายการบัญชีเดิมของใบเบิกนี้ในสมุดบัญชีองค์กร"," Confirmation reverses the original posting for this claim in the company ledger.")
            : t(" เมื่อยืนยัน ระบบจะบันทึกรายการนี้ในสมุดบัญชีองค์กร"," Confirmation creates a journal entry in the company ledger.")}</p>}
        {intent.action==="task"&&<p>{r.tasks.find(task=>task.key===intent.task_key)?.title_th} · {intent.completed?t("เสร็จ","Done"):t("รอดำเนินการ","Pending")}</p>}
        {intent.action==="approve"&&<p>{t("เมื่ออนุมัติครบ ระบบจะปิดงวด","Final approval closes this period.")}
          {r.transfer_state==="projected"&&t(" และโอนผลดำเนินงานเข้ากำไรสะสม 3200"," Year-end results transfer to retained earnings 3200.")}</p>}
        {intent.action==="return"&&<label>{t("เหตุผลส่งกลับ","Reason for return")}<textarea className="cl-input" value={note} disabled={busy} maxLength={200} onChange={e=>setNote(e.target.value)}/></label>}
        {intent.action==="lock"&&<label>{t("ล็อกถาวรแล้วเปิดงวดกลับไม่ได้ พิมพ์","Irreversible final lock. This period cannot reopen. Type")} <b>{lockPhrase(period)}</b>
          <input className="cl-input" data-testid="gl-lock-phrase" autoComplete="off" disabled={busy} value={phrase} onChange={e=>setPhrase(e.target.value)}/></label>}
        <div className="gl-tools"><button className="cl-btn" disabled={busy} onClick={()=>select()}>{t("ยกเลิก","Cancel")}</button>
          <button className="cl-btn cl-btn-primary" data-testid="gl-confirm" disabled={busy||invalid} onClick={()=>void confirm()}>{t("ยืนยัน","Confirm")} · {actionLabel}</button>
        </div>
      </section>}
    </section>
    {printing&&<StatementPrint r={r} s={report} t={t} read={read} close={()=>setPrinting(false)}
      stale={()=>{setPrinting(false);setReport(undefined);setIssue(409)}}/>}
  </>;
}
