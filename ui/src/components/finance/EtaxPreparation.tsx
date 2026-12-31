import { useEffect, useRef, useState, type FormEvent } from "react";
import { notifyUnauthorized } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { formatSatangTHB as money } from "../../lib/money";
import { workspaceFetch } from "../../lib/workspaceFetch";
import type { DocumentPacket } from "./documentPacket";
import { verifyEtaxXml } from "./etaxXml";
import "./etax-preparation.css";

const units = {
  BX:["กล่อง","Box"], C62:["หน่วย","One"], DAY:["วัน","Day"], E48:["หน่วยบริการ","Service unit"],
  EA:["แต่ละชิ้น","Each"], GRM:["กรัม","Gram"], H87:["ชิ้น","Piece"], HUR:["ชั่วโมง","Hour"],
  KGM:["กิโลกรัม","Kilogram"], LTR:["ลิตร","Litre"], MIN:["นาที","Minute"], MLT:["มิลลิลิตร","Millilitre"],
  MON:["เดือน","Month"], MTR:["เมตร","Metre"], PK:["ห่อ","Package"], SET:["ชุด","Set"],
};
const problems = new Map([
  ["etax_party",["ตรวจชื่อ ที่อยู่ เลขผู้เสียภาษีนิติบุคคล และรหัสสาขาของทั้งสองฝ่ายในต้นฉบับ","Check both companies’ names, addresses, tax IDs and branch codes on the issued document."]],
  ["etax_address",["ตรวจเลขที่อาคาร รหัสตำบล และรหัสไปรษณีย์","Check the building number, subdistrict code and postcodes."]],
  ["etax_invalid",["ตรวจเลขเอกสาร ที่อยู่ และรายการให้ตรงกับเอกสารที่ออกไว้","Verify the number, addresses and items against the issued document."]],
  ["etax_lines",["ตรวจหน่วย จำนวนเต็ม ราคาก่อนภาษี และประเภทภาษีแต่ละรายการ","Check each unit, whole quantity, pre-tax price and tax choice."]],
  ["etax_totals",["ยอดรายการและภาษีไม่ตรงกับเอกสารที่ออกไว้","Line and tax totals do not match the issued document."]],
  ["etax_receipt",["ตรวจเลขที่และวันเวลาออกใบเสร็จตามทะเบียนกับการรับชำระเต็มจำนวนครั้งเดียว","Check the registered number and issue time against the single verified full payment."]],
  ["etax_unsupported",["ยังไม่รองรับเอกสารนี้ ตรวจสกุลเงิน ส่วนลด และภาษีหัก ณ ที่จ่าย","Unsupported document. Check currency, discounts and withholding."]],
]);
type Props = { p: DocumentPacket };
const bangkokMinute=(time:number)=>new Date(time+7*3_600_000).toISOString().slice(0,16);

export default function EtaxPreparation({p}:Props) {
  const [open,setOpen]=useState(false);
  const th=useI18n().locale==="th";
  return <details className="etax" onToggle={e=>setOpen(e.currentTarget.open)}>
    <summary>{th?"เตรียม":"Prepare"} {p.kind==="receipt"?"e-Receipt · T01":"e-Tax Invoice · 388"} <span>{th?"XML รอลงนาม":"Unsigned XML"}</span></summary>
    {open && <PreparationForm p={p}/>}
  </details>;
}

function PreparationForm({p}:Props) {
  const th=useI18n().locale==="th";
  const t=(thai:string,en:string)=>th?thai:en;
  const receipt=p.kind==="receipt";
  const sourceDate=receipt?p.paid_on!:p.issue_date;
  const [issued,setIssued]=useState("");
  const [reconciled,setReconciled]=useState(false);
  const [reviewed,setReviewed]=useState(false);
  const [fields,setFields]=useState({seller_postcode:"",building_number:"",subdistrict_code:"",buyer_postcode:"",receipt_number:""});
  const [lines,setLines]=useState(()=>p.lines.map(line=>({
    unit_code:line.unit && Object.hasOwn(units,line.unit)?line.unit:"",
    tax_type:line.tax_rate_bps===700?"VAT":"",
  })));
  const [busy,setBusy]=useState(false);
  const [error,setError]=useState("");
  const [result,setResult]=useState<{url:string;sha256:string;xml:string}>();
  const request=useRef<AbortController | null>(null);
  useEffect(()=>()=>request.current?.abort(),[]);
  useEffect(()=>()=>{if(result)URL.revokeObjectURL(result.url)},[result]);

  const number=receipt?fields.receipt_number.trim():p.number;
  const duplicate=receipt && number.toUpperCase()===p.number.toUpperCase();
  const date=receipt?issued.slice(0,10):p.issue_date;
  const receiptTime=issued+":00+07:00";
  const earliest=(sourceDate>p.issue_date?sourceDate:p.issue_date)+"T00:00";
  const latest=bangkokMinute(Date.now());
  const instant=Date.parse(receiptTime);
  const validTime=issued>=earliest && issued<=latest && Number.isFinite(instant) && bangkokMinute(instant)===issued;
  const exemptOnly=!receipt && lines.every(line=>line.tax_type==="FRE");
  const postcode=/^[1-9]\d{4}$/;
  const complete=reviewed && postcode.test(fields.seller_postcode) && postcode.test(fields.buyer_postcode) &&
    /^\d{6}$/.test(fields.subdistrict_code) && fields.building_number.trim() && number && !duplicate && !exemptOnly &&
    (!receipt || (validTime && reconciled)) &&
    lines.every(line=>Object.hasOwn(units,line.unit_code) && (line.tax_type==="VAT" || line.tax_type==="FRE"));
  function reset(){
    request.current?.abort();
    setReviewed(false);
    setBusy(false);
    setResult(undefined);
    setError("");
  }
  function field(name:keyof typeof fields,label:string,length:number,numeric=false){
    return <label>{label}<input className="cl-input" name={name} required value={fields[name]} maxLength={length}
      inputMode={numeric?"numeric":"text"} pattern={numeric?`[0-9]{${length}}`:undefined}
      onChange={e=>{reset();if(name==="receipt_number")setReconciled(false);setFields({...fields,[name]:e.target.value})}}/></label>;
  }
  function choose(index:number,key:"unit_code"|"tax_type",value:string){
    reset();
    setLines(lines.map((line,i)=>i===index?{...line,[key]:value}:line));
  }

  async function prepare(e:FormEvent){
    e.preventDefault();
    if(!complete || busy || result)return;
    setError("");
    const task=new AbortController();
    request.current=task;
    setBusy(true);
    try {
      const input={kind:p.kind,org_id:p.org_id,expected_number:p.number,lines,
        seller_postcode:fields.seller_postcode,building_number:fields.building_number.trim(),
        subdistrict_code:fields.subdistrict_code,buyer_postcode:fields.buyer_postcode,
        ...(receipt && {payment_id:p.payment_id,receipt_number:number,receipt_issued_at:receiptTime})};
      const response=await workspaceFetch("/api/v2/finance/invoices/"+p.id+"/etax",{
        method:"POST",credentials:"same-origin",cache:"no-store",redirect:"error",signal:task.signal,
        headers:{"Content-Type":"application/json"},body:JSON.stringify(input),
      });
      if(task.signal.aborted)return;
      if(response.status===401)notifyUnauthorized();
      const data=await response.json();
      if(task.signal.aborted)return;
      if(response.status!==200){
        const message=problems.get(data?.error);
        setError(message?message[th?0:1]:t("ตรวจสิทธิ์และเปิดเอกสารล่าสุดอีกครั้ง","Check access and reopen the latest document."));
        return;
      }
      if(data.id!==p.id || data.org_id!==p.org_id || data.kind!==p.kind || data.number!==number ||
         data.issue_date!==date || data.total_satang!==p.total_satang || data.vat_satang!==p.vat_satang ||
         data.status!=="awaiting_signature" || typeof data.xml!=="string")
        throw new Error("Invalid unsigned document");
      verifyEtaxXml(data.xml,p,input);
      const bytes=new TextEncoder().encode(data.xml);
      const digest=await crypto.subtle.digest("SHA-256",bytes);
      const sha256=Array.from(new Uint8Array(digest),b=>b.toString(16).padStart(2,"0")).join("");
      if(sha256!==data.sha256)throw new Error("Digest mismatch");
      if(!task.signal.aborted)setResult({sha256,xml:data.xml,url:URL.createObjectURL(new Blob([bytes],{type:"application/xml"}))});
    } catch {
      if(!task.signal.aborted)setError(t("ตรวจสอบเอกสารหรือ SHA-256 ไม่สำเร็จ กรุณาเปิดเอกสารแล้วลองอีกครั้ง","Could not verify the document or SHA-256. Reopen the document and retry."));
    } finally { if(!task.signal.aborted)setBusy(false) }
  }

  if(!globalThis.crypto?.subtle?.digest || !URL.createObjectURL || !globalThis.DOMParser)
    return <p role="alert">{t("เปิดผ่าน HTTPS หรือ localhost ในเบราว์เซอร์ที่ตรวจ XML และ SHA-256 และบันทึกไฟล์ได้","Use HTTPS or localhost in a browser that supports XML, SHA-256 and file downloads.")}</p>;
  if(p.discount_satang || p.wht_satang || p.lines.some(l=>!Number.isInteger(Number(l.quantity)) || ![0,700].includes(l.tax_rate_bps)))
    return <p role="alert">{t("รองรับจำนวนเต็ม VAT 7% หรือ 0% และยกเว้นภาษี เฉพาะเอกสารที่ไม่มีส่วนลดหรือภาษีหัก ณ ที่จ่าย","Requires whole quantities, VAT 7%, VAT 0% or exemption, and no discount or withholding.")}</p>;
  return <form autoComplete="off" aria-busy={busy} onSubmit={e=>void prepare(e)}>
    <p><strong>{p.number}</strong> · {receipt?t("รับชำระ","Paid"):t("ออกเมื่อ","Issued")} {sourceDate.split("-").reverse().join("/")} · VAT {money(p.vat_satang)} · <strong>{t("รวม","Total")} {money(p.total_satang)}</strong></p>
    <p>{t("สำหรับนิติบุคคลไทยทั้งสองฝ่าย ไฟล์มีเลขผู้เสียภาษีเต็ม ให้เลือกโฟลเดอร์ในเครื่องที่ไม่ซิงก์กับคลาวด์ ระบบยังไม่ลงนามหรือส่งเอกสาร","Both parties must be Thai companies. The file contains full tax IDs. Choose a local folder with cloud sync off. Nothing is signed or sent.")}</p>
    <fieldset disabled={busy}>
      {receipt && <div className="etax-register">
        {field("receipt_number",t("เลขที่ใบเสร็จตามทะเบียน","Registered receipt number"),16)}
        <label>{t("วันและเวลาออกใบเสร็จตามทะเบียน (เวลาไทย)","Registered issue date and time (Bangkok)")}
          <input className="cl-input" name="receipt_issued_at" type="datetime-local" required step={60}
            min={earliest} max={latest} value={issued} aria-invalid={!!issued && !validTime}
            onChange={e=>{reset();setReconciled(false);setIssued(e.target.value)}}/>
        </label>
        <p>{t("ใช้เลขที่ออกไว้แล้ว แยกจากใบแจ้งหนี้ ระบบไม่ลงทะเบียน ไม่จองเลข และไม่ตรวจเลขซ้ำในทะเบียน","Use the issued receipt number, distinct from the invoice. This does not register or reserve it, or check uniqueness in the register.")}</p>
        {duplicate && <p role="alert">{t("เลขที่ใบเสร็จซ้ำกับใบแจ้งหนี้","Receipt number matches the invoice.")}</p>}
        {issued && !validTime && <p role="alert">{t("เลือกเวลาไม่เกินปัจจุบัน และวันที่ไม่ก่อนวันรับชำระหรือวันที่ออกใบแจ้งหนี้","Use a date on or after both payment and invoice dates, up to the current time.")}</p>}
        <label className="etax-confirm">
          <input name="receipt_reconciled" type="checkbox" required checked={reconciled}
            disabled={!number || duplicate || !validTime} onChange={e=>{reset();setReconciled(e.target.checked)}}/>
          <span>{t("ผู้ขายตรวจทะเบียนแล้วว่าเลขที่และวันเวลาออกใบเสร็จตรงกับรายการรับเงินที่ยืนยันแล้ว","As the seller, I checked the register and matched this number and issue time to verified payment")} <strong>{p.payment_id}</strong></span>
        </label>
      </div>}
      <div className="etax-address">
        {field("building_number",t("บ้านเลขที่ผู้ขาย","Seller building no."),16)}
        {field("subdistrict_code",t("รหัสตำบลผู้ขาย 6 หลัก","Seller subdistrict (6 digits)"),6,true)}
        {field("seller_postcode",t("รหัสไปรษณีย์ผู้ขาย 5 หลัก","Seller postcode (5 digits)"),5,true)}
        {field("buyer_postcode",t("รหัสไปรษณีย์ผู้ซื้อ 5 หลัก","Buyer postcode (5 digits)"),5,true)}
      </div>
      {p.lines.map((line,i)=><div key={i} className="etax-line" role="group" aria-label={`${i+1}. ${line.description}`}>
        <div><strong>{i+1}. {line.description}</strong><p>{line.quantity} {line.unit} · {money(line.amount_satang)}</p></div>
        <label>{t("หน่วย","Unit")} · UNECE
          <select name={"unit-"+i} className="cl-input" required value={lines[i].unit_code}
            disabled={!!line.unit && Object.hasOwn(units,line.unit)} onChange={e=>choose(i,"unit_code",e.target.value)}>
            <option value="">{t("เลือกหน่วย","Select unit")}</option>
            {Object.entries(units).map(([code,label])=><option key={code} value={code}>{code} · {label[th?0:1]}</option>)}
          </select>
        </label>
        <label>{t("ประเภทภาษี","Tax treatment")}
          <select name={"tax-"+i} className="cl-input" required value={lines[i].tax_type}
            disabled={line.tax_rate_bps===700} onChange={e=>choose(i,"tax_type",e.target.value)}>
            {line.tax_rate_bps===700?<option value="VAT">VAT 7%</option>:<>
              <option value="">{t("เลือกประเภท","Select tax")}</option>
              <option value="VAT">VAT 0%</option>
              <option value="FRE">FRE · {t("ยกเว้น VAT","Exempt")}</option>
            </>}
          </select>
        </label>
      </div>)}
      <label className="etax-confirm">
        <input name="privacy_review" type="checkbox" required checked={reviewed}
          onChange={e=>{reset();setReviewed(e.target.checked)}}/>
        <span>{t("ตรวจข้อความและรายการต้นฉบับแล้วว่าไม่มีข้อมูลผู้ป่วยหรือเลขประจำตัวบุคคล ระบบตรวจอัตโนมัติอาจพบไม่ครบ","I checked the source text and items for patient data and personal IDs and found none. Automated checks can miss details.")}</span>
      </label>
    </fieldset>
    {lines.some(line=>!line.tax_type || !line.unit_code) && <p>{t("เลือกหน่วยให้ครบ และระบุ VAT 0% หรือยกเว้น VAT ตามต้นฉบับ","Complete every unit and distinguish zero-rated from exempt lines using the source records.")}</p>}
    {exemptOnly && <p role="alert">{t("ทุกรายการยกเว้น VAT กรุณาเตรียมจากใบเสร็จ","All lines are exempt. Prepare an e-Receipt instead.")}</p>}
    {error && <p role="alert">{error}</p>}
    {result ? <div className="etax-result" role="status">
      <strong>{number} · {t("รอลงลายมือชื่อดิจิทัล","Awaiting digital signature")}</strong>
      {receipt && <p>{t("ออกใบเสร็จ","Receipt issued")} {date.split("-").reverse().join("/")} {issued.slice(11)} {t("เวลาไทย","Bangkok time")}</p>}
      <code>SHA-256 · {result.sha256}</code>
      <a className="cl-btn cl-btn-primary" href={result.url} download={`e-${p.kind}-${date}-${result.sha256.slice(0,12)}-unsigned.xml`}
        data-sha256={result.sha256} onClick={e=>{
          type MacWindow = {webkit?:{messageHandlers?:{obserpSaveEtax?:{postMessage(xml:string):void}}}};
          const save=(window as MacWindow).webkit?.messageHandlers?.obserpSaveEtax;
          if(!save)return;
          e.preventDefault();
          if(e.isTrusted)save.postMessage(result.xml);
        }}>
        {t("ดาวน์โหลด XML ที่ยังไม่ลงนาม","Download unsigned XML")}
      </a>
      <p>{t("หากแอปไม่บันทึกไฟล์ ให้เปิดเอกสารผ่านเบราว์เซอร์แล้วเตรียมอีกครั้ง","If the app cannot save the file, reopen and prepare it in a browser.")}</p>
    </div>:<button type="submit" className="cl-btn cl-btn-primary" disabled={!complete || busy}>
      {busy?t("กำลังตรวจสอบ…","Checking…"):t("ตรวจสอบและเตรียม XML","Check and prepare XML")}
    </button>}
  </form>;
}
