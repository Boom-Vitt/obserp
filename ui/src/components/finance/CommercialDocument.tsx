import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal, flushSync } from "react-dom";
import { fetchJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { valueLabel } from "../../lib/labels";
import { formatSatangTHB as money } from "../../lib/money";
import { useAuthSession } from "../AuthGate";
import { documentPacket, missingEvidence, type DocumentPacket, type FormKind } from "./documentPacket";
import EtaxPreparation from "./EtaxPreparation";
import "./commercial-document.css";

const headings = {
  quote: ["ใบเสนอราคา","Quotation"], invoice: ["ใบแจ้งหนี้","Invoice"],
  tax: ["ใบกำกับภาษี","Tax invoice"], receipt: ["ใบเสร็จรับเงิน","Receipt"],
};
const civil = (date: string) => date.split("-").reverse().join("/");
const percent = (bps: number) => (bps/100).toLocaleString("en-US",{ maximumFractionDigits:2 }) + "%";

function Party({label, data}: {label:string; data:DocumentPacket["seller"]}) {
  return <div className="doc-party">
    <small>{label}</small><strong>{data.name || "ไม่ระบุ"}</strong>
    {data.address && <p>{data.address}</p>}
    {data.tax_id && <p>เลขประจำตัวผู้เสียภาษี {data.tax_id}</p>}
    {data.branch_code && <p>{data.branch_code==="00000" ? "สำนักงานใหญ่" : "สาขาที่"} {data.branch_code}</p>}
  </div>;
}

export function Paper({p, start=0, end=p.lines.length, page}: {
  p:DocumentPacket;start?:number;end?:number;page?:string;
}) {
  const draft = p.status==="draft";
  const receipt = p.kind==="receipt";
  const [name, en] = headings[p.kind];
  const stamp = missingEvidence(p).length ? "ข้อมูลไม่ครบ · สำหรับตรวจสอบ" :
    draft ? "ฉบับร่าง · DRAFT" : receipt ? "หลักฐานชำระเงิน · สำเนา" :
      p.kind==="tax" ? "สำเนาใบกำกับภาษี" : p.kind==="quote" ? "ข้อมูลปัจจุบัน" : "สำเนา · COPY";
  const deadline = p.valid_until ?? p.due_date;
  const sum = (label:string,n:number,major=false) => <div className={major ? "doc-emphasis" : ""}>
    <span>{label}</span><b>{money(n)}</b></div>;
  return <article className="doc-paper" lang="th">
    <table className="doc-table">
      <colgroup><col/><col/><col/><col/><col/></colgroup>
      <thead>
        <tr><td colSpan={5}>
          <div className="doc-mast">
            <div><span className="doc-stamp">{stamp}</span><h2>{name}</h2><small>{en} · THB</small></div>
            <section><strong>{receipt ? "อ้างอิงใบแจ้งหนี้ " : "เลขที่ "}{p.number}</strong>
              <p>{draft ? "วันที่เอกสาร" : receipt ? "วันที่ใบแจ้งหนี้" : "วันที่ออก"} {civil(p.issue_date)}</p>
              {receipt && p.paid_on ? <p>วันที่รับชำระ {civil(p.paid_on)}</p> :
                deadline && <p>{p.kind==="quote" ? "ยืนราคาถึง" : "ครบกำหนด"} {civil(deadline)}</p>}
              {!receipt && <p>{valueLabel(p.status,"th")}</p>}
            </section>
          </div>
          <div className="doc-parties">
            <Party label={receipt ? "ผู้รับเงิน · Payee" : "ผู้ขาย · Seller"} data={p.seller}/>
            <Party label={receipt ? "ผู้ชำระ · Payer" : "ผู้ซื้อ · Buyer"} data={p.buyer}/>
          </div>
        </td></tr>
        <tr>{["รายการ · Description","จำนวน","ราคา/หน่วย","VAT","มูลค่า (บาท)"].map(h=><th scope="col" key={h}>{h}</th>)}</tr>
      </thead>
      <tbody>{p.lines.slice(start,end).map((line,i)=><tr key={i}>
        <td><span>{start+i+1}.</span> {line.description}</td><td>{line.quantity} {line.unit}</td>
        <td>{money(line.unit_price_satang)}</td><td>{percent(line.tax_rate_bps)}</td>
        <td>{money(line.amount_satang)}</td>
      </tr>)}</tbody>
      {end===p.lines.length && <tbody className="doc-end"><tr><td colSpan={5}>
        <div className="doc-final">
          <section><small>รายละเอียดภาษี · VAT</small>
            <p>{p.prices_include_vat ? "ราคารวมภาษีมูลค่าเพิ่มแล้ว" : "ราคายังไม่รวมภาษีมูลค่าเพิ่ม"}</p>
            {p.vat_by_rate.map(r=><div className="doc-rate" key={r.rateBps}>
              <strong>{percent(r.rateBps)}</strong> ฐาน {money(r.baseSatang)} · ภาษี {money(r.vatSatang)}
            </div>)}
            {receipt && <p>วิธีชำระเงิน {valueLabel(p.payment_method,"th")}<br/>อ้างอิงการชำระเงิน {p.payment_id}</p>}
          </section>
          <div className="doc-totals">
            {sum("รวมรายการ",p.subtotal_satang)}
            {p.discount_satang>0 && sum("หักส่วนลด",p.discount_satang)}
            {sum("มูลค่าก่อนภาษี",p.total_satang-p.vat_satang)}
            {sum("ภาษีมูลค่าเพิ่ม",p.vat_satang)}
            {sum("รวมทั้งสิ้น",p.total_satang,!p.wht_satang && !receipt)}
            {p.wht_satang>0 && sum("หักภาษี ณ ที่จ่าย",p.wht_satang)}
            {receipt ? sum("รับชำระแล้ว",p.paid_satang!,true) : p.wht_satang>0 && sum("ยอดสุทธิ",p.net_satang,true)}
          </div>
        </div>
        <div className="doc-foot">{p.kind==="tax" ? "สำเนาจากข้อมูลที่ออกไว้ · ไม่ใช่ใบกำกับภาษีอิเล็กทรอนิกส์" :
          receipt ? "หลักฐานการรับชำระตามใบแจ้งหนี้ · ไม่ใช่ต้นฉบับใบเสร็จหรือใบกำกับภาษี" :
            "เอกสารนี้ไม่ใช่ใบเสร็จรับเงินหรือใบกำกับภาษี"}</div>
      </td></tr></tbody>}
    </table>
    {page && <footer className="doc-folio">{p.number} · {page}
      {end < p.lines.length && <strong>มีรายการต่อหน้าถัดไป · Continued</strong>}
    </footer>}
  </article>;
}

// Chromium and WebKit can suppress a repeated thead taller than a
// quarter page. Measure the exact A4 composition and repeat the full header
// ourselves. Leave a tolerance for print margins and renderer rounding.
export function pageCuts(rows:number[], allowance:number, totals:number) {
  if (!(allowance > totals) || !rows.length) throw new Error("Page too short");
  const ends:number[]=[];
  let left=allowance;
  rows.forEach((height,i)=>{
    const needed=height+(i===rows.length-1 ? totals : 0);
    if (!(height>0) || needed>allowance) throw new Error("Row too tall");
    if (needed>left) {ends.push(i);left=allowance}
    left-=height;
  });
  return [...ends,rows.length];
}
export function measure() {
  const table=document.querySelector<HTMLTableElement>("#obserp-print .doc-table")!;
  const height=table.offsetWidth * 240/182;
  return pageCuts(Array.from(table.tBodies[0].rows, row=>row.getBoundingClientRect().height),
    height-table.tHead!.offsetHeight,table.tBodies[1].offsetHeight);
}

type Bridge = {postMessage(value:{action:"printDocument"}):void};
export function printCurrent() {
  const handlers = (window as unknown as {webkit?:{messageHandlers?:Record<string, Bridge>}}).webkit?.messageHandlers;
  const bridge = handlers?.obserpPrint ?? handlers?.obserpNative;
  if (bridge) bridge.postMessage({action:"printDocument"});
  else window.print();
}

function Preview({kind,id,org,close}: {kind:FormKind;id:string;org:string;close:()=>void}) {
  const th=useI18n().locale==="th";
  const {session}=useAuthSession();
  const canPrepare=session?.role==="owner" && Array.isArray(session.permissions) && session.permissions.includes("finance:access")
    && (session.operating_site===null || (typeof session.operating_site==="string" && session.operating_site.trim()!==""))
    && !session.bot_only_mode && session.surface_mode!=="harness";
  const modal=useRef<HTMLDialogElement>(null);
  const [packet,setPacket]=useState<DocumentPacket>();
  const [notice,setNotice]=useState("");
  const [busy,setBusy]=useState(false);
  const [pages,setPages]=useState<number[]>();
  const request=useRef<AbortController | null>(null);
  const url = kind==="quote" ? "/api/v2/finance/quotes/"+id+"/print" :
    "/api/v2/finance/invoices/"+id+"/print?kind="+kind;
  const unavailable=kind==="receipt" ? (th ? "ต้องมีสิทธิ์ดูและชำระเต็มจำนวนครั้งเดียวที่ตรวจสอบแล้ว โดยไม่มีการคืนเงินหรือกลับรายการ" :
    "Requires access and one verified full payment with no refund or reversal.") :
    kind==="tax" ? (th ? "ต้องมีสิทธิ์ดูและมีใบกำกับภาษีเต็มรูปที่ออกแล้ว" : "Requires access and an issued full tax invoice.") : th ? "เปิดแบบฟอร์มไม่ได้ โปรดตรวจสอบสิทธิ์และข้อมูลเอกสาร" : "Check document evidence and access.";
  const unsupported=th ? "หากไม่มีหน้าต่างพิมพ์ ให้เปิดเอกสารในเบราว์เซอร์ที่รองรับการพิมพ์" : "If no dialog appears, use a browser that supports printing.";
  async function load(print:boolean) {
    const task=new AbortController();
    request.current?.abort();
    request.current=task;
    setBusy(true);setNotice("");setPages(undefined);
    try {
      const data=await fetchJSON<unknown>(url,{signal:task.signal,cache:"no-store"});
      const next=documentPacket(data,kind,id,org);
      if(task.signal.aborted || !modal.current?.open) return;
      setPacket(next);
      if(!print || missingEvidence(next).length) return;
      if(JSON.stringify(packet)!==JSON.stringify(next)){
        setNotice(th?"ข้อมูลเปลี่ยน กรุณาตรวจสอบอีกครั้ง":"Document changed. Review before printing.");return;
      }
      try {
        await document.fonts.ready;
        if (task.signal.aborted || !modal.current?.open) return;
        flushSync(()=>setPages([]));
        const cuts=measure();
        flushSync(()=>setPages(cuts));
        printCurrent();
        setNotice(unsupported);
      } catch {setPages(undefined);setNotice(unsupported)}
    } catch {
      if(!task.signal.aborted){setNotice(unavailable);setPacket(undefined);setPages(undefined)}
    } finally {if(!task.signal.aborted)setBusy(false)}
  }
  useLayoutEffect(()=>{
    const dialog=modal.current!;
    dialog.showModal();
    void load(false);
    return ()=>{request.current?.abort();dialog.close()};
  },[]);
  useEffect(()=>{
    function finish(){setPages(undefined)}
    window.addEventListener("afterprint",finish);
    return ()=>window.removeEventListener("afterprint",finish);
  },[]);
  const missing=packet && missingEvidence(packet);
  return createPortal(<>
    <dialog className="doc-window" ref={modal} aria-label={headings[kind][th?0:1]} onCancel={close}
      onClick={e=>e.stopPropagation()}>
      <div className="doc-bar">
        <button type="button" className="cl-btn" onClick={close}>{th?"ปิด":"Close"}</button>
        <button type="button" className="cl-btn cl-btn-primary" disabled={!packet || busy || !!missing?.length}
          onClick={()=>void load(true)}>{th?"พิมพ์ / บันทึก PDF":"Print / Save PDF"}</button>
      </div>
      {busy && <p role="status">{th?"กำลังตรวจสอบเอกสาร…":"Checking document…"}</p>}
      {notice && <p role="status">{notice}</p>}
      {!!missing?.length && <p role="alert">{th?"ข้อมูลไม่ครบ":"Incomplete evidence"} · {missing.join(" · ")}</p>}
      {packet && !busy && !missing?.length && canPrepare &&
        ((kind==="tax" && ["sent","overdue","partially_paid","paid"].includes(packet.status)) || (kind==="receipt" && packet.status==="paid")) &&
        <EtaxPreparation p={packet}/>}
      {packet && <Paper p={packet}/>}
    </dialog>
    {pages && packet && <div id="obserp-print" aria-hidden="true" data-ready={!!pages.length}>
      {pages.length ? pages.map((end,i)=><Paper key={i} p={packet} start={pages[i-1] ?? 0} end={end}
        page={String(i+1)+" / "+pages.length}/>) : <Paper p={packet}/>}
    </div>}
  </>,document.body);
}

export default function CommercialDocument({type,id}: {type:"quote"|"invoice";id:string}) {
  const {session,ready}=useAuthSession();
  const th=useI18n().locale==="th";
  const [active,setActive]=useState<{kind:FormKind;scope:string}>();
  if(!ready || !session?.authenticated || !session.org_id || !session.user_id ||
     !/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(id))return null;
  const scope=JSON.stringify([id,session.org_id,session.user_id,session.session_id,session.aal,session.role,session.roles,session.permissions,session.operating_site,session.allowed_sites,session.allowed_departments,session.effective_tabs,session.surface_mode,session.bot_only_mode]);
  if(active && active.scope!==scope)setActive(undefined);
  const options:FormKind[]=type==="quote"?["quote"]:["invoice","tax","receipt"];
  return <div className="doc-actions" onClick={e=>e.stopPropagation()}>
    {options.map(kind=><button type="button" key={kind} className="cl-btn" aria-haspopup="dialog"
      data-testid={"open-form-"+kind} onClick={()=>setActive({kind,scope})}>{th?"ดู"+headings[kind][0]:"View "+headings[kind][1]}</button>)}
    {active?.scope===scope && <Preview key={scope+active.kind} id={id} org={session.org_id} kind={active.kind} close={()=>setActive(undefined)}/>}
  </div>;
}
