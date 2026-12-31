import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { flushSync } from "react-dom";
import { useAccess, useAuthSession } from "../components/AuthGate";
import { fetchJSON } from "../lib/api";
import { formatBaht } from "../lib/erpSuiteApi";
import { useI18n } from "../lib/i18n";
import { branchCodeLabel, formatDateValue, valueLabel } from "../lib/labels";
import "./withholding.css";

interface Certificate {
  reference: string;
  period: string;
  payee_ref: string;
  income_type: string;
  gross_satang: number;
  wht_satang: number;
  form: string;
}

// Certificate numbers are WHT-<5-digit branch>-<year>-<run> (allocate_branch_document_number); 00000 is the head office.
function branchOf(reference: string, th: boolean): string {
  return branchCodeLabel(/^WHT-(\d{5})-/.exec(reference)?.[1] ?? "00000", th ? "th" : "en");
}

export default function WithholdingPage() {
  const { ready, session } = useAuthSession();
  const access = useAccess();
  const { locale, routeTitle } = useI18n();
  const th = locale === "th";
  const today = new Date();
  const [period, setPeriod] = useState(() => `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, "0")}`);
  if (!ready || !session?.authenticated || !access.canPath("/withholding")) return null;

  const valid = /^20\d{2}-(0[1-9]|1[0-2])$/.test(period);
  const scope = JSON.stringify([session.org_id, session.user_id, session.session_id, session.operating_site,
    session.role, session.roles, session.permissions, session.allowed_sites, session.allowed_departments, session.effective_tabs]);
  return <section className="space-y-3 withholding">
    <h1 className="cl-page-title" data-testid="page-title">{routeTitle("withholding")}</h1>
    <div className="cl-row print-controls">
      <label>{th ? "เดือนภาษี" : "Tax period"} <input className="cl-input" type="month" min="2000-01" max="2099-12"
        required value={period} aria-invalid={!valid} aria-describedby={valid ? undefined : "withholding-month-error"}
        onChange={({ target }) => setPeriod(target.validity?.badInput ? "" : target.value)} /></label>
      {!valid && <p id="withholding-month-error" role="alert">{th
        ? "กรอกเดือนภาษีในรูปแบบ YYYY-MM ตั้งแต่ 2000-01 ถึง 2099-12"
        : "Enter a tax month in YYYY-MM format from 2000-01 to 2099-12."}</p>}
    </div>
    {valid && <CertificateReport key={scope + period} scope={scope} period={period} />}
  </section>;
}

function CertificateReport({ scope, period }: { scope: string; period: string }) {
  const { locale } = useI18n();
  const th = locale === "th";
  const [search, setSearch] = useState("");
  const certificates = useQuery({
    queryKey: ["withholding", period, scope],
    queryFn: ({ signal }) => fetchJSON<{ period: string; certificates: Certificate[] }>(
      "/api/v2/erp/tax/withholding?period=" + encodeURIComponent(period), { signal }),
    staleTime: 0,
    gcTime: 0,
  });
  if (certificates.fetchStatus !== "idle" || certificates.isPending || certificates.isPlaceholderData) {
    return <p className="print-controls" role="status">{th ? "กำลังโหลดหนังสือรับรอง" : "Loading certificates"} · {period}</p>;
  }
  const report = certificates.data;
  const byReference = !certificates.isError && report?.period === period ? groupCertificates(report.certificates, period) : null;
  if (!byReference) {
    const invalid = !certificates.isError || certificates.error instanceof SyntaxError;
    return <div className="cl-row print-controls">
      <p role="alert">{th ? "โหลดหนังสือรับรองไม่ได้" : "Could not load certificates"} · {period}
        {invalid && (th ? " ข้อมูลไม่ถูกต้องหรือไม่ครบถ้วน" : ". Certificate data is invalid or incomplete.")}</p>
      <button className="cl-btn" type="button" onClick={() => void certificates.refetch()}>{th ? "ลองอีกครั้ง" : "Retry"}</button>
    </div>;
  }
  if (!byReference.size) {
    return <p className="print-controls" role="status">{th ? "ไม่พบหนังสือรับรองในเดือนนี้" : "No certificates for this month"} · {period}</p>;
  }
  const normalizePayee = (value: string) => value.toLowerCase().replace(/[๐-๙]/g, digit => String(digit.charCodeAt(0) - 0x0e50));
  const term = normalizePayee(search.trim());
  const groups = [...byReference].filter(([, lines]) => normalizePayee(lines[0].payee_ref).includes(term));
  const count = byReference.size;
  let summary = th ? `ทั้งหมด ${count} ฉบับ` : `All certificates (${count})`;
  if (term) summary = th ? `ตรงกับการค้นหา ${groups.length} จาก ${count} ฉบับ` : `Matching certificates (${groups.length} of ${count})`;
  if (!groups.length) summary = th ? "ไม่พบผู้ถูกหักภาษีที่ตรงกับการค้นหา" : "No matching payee";
  const heads = th ? ["ประเภทเงินได้", "แบบยื่นภาษี", "เงินได้ที่จ่าย", "ภาษีที่หักไว้"] : ["Income type", "Filing form", "Gross income", "Tax withheld"];
  return <>
    <div className="cl-row print-controls">
      <label>{th ? "ค้นหารหัสผู้ถูกหักภาษี" : "Payee reference"} <input className="cl-input" type="search"
        value={search} onChange={e => setSearch(e.target.value)} /></label>
      {search && <button className="cl-btn" type="button" onClick={() => setSearch("")}>{th ? "ล้างการค้นหา" : "Clear search"}</button>}
    </div>
    <div className="cl-row print-controls">
      <p id="withholding-scope" role="status">{period} · {summary}</p>
      {groups.length > 0 && <PrintCertificates key={term} filtered={Boolean(term)} th={th} />}
    </div>
    {groups.map(([reference, lines]) => <article className="cl-card space-y-2" key={reference}>
      <h2>หนังสือรับรองการหักภาษี ณ ที่จ่าย (50 ทวิ)</h2>
      <p>{th ? "เลขที่" : "No."} {reference} · {branchOf(reference, th)} · {formatDateValue(lines[0].period, locale, true)}</p>
      <p>{th ? "ผู้ถูกหักภาษี" : "Payee"} · {lines[0].payee_ref}</p>
      <div className="overflow-x-auto"><table className="cl-table cl-table-stack">
        <thead><tr>{heads.map((h) => <th key={h}>{h}</th>)}</tr></thead>
        <tbody>{lines.map((c, i) => <tr key={i}><td data-label={heads[0]}>{valueLabel(c.income_type, locale)}</td><td data-label={heads[1]}>{c.form}</td>
          <td data-label={heads[2]}>{formatBaht(c.gross_satang)}</td><td data-label={heads[3]}>{formatBaht(c.wht_satang)}</td></tr>)}</tbody>
      </table></div>
    </article>)}
  </>;
}

// Reject the entire report before filtering so a bad line can never leave a partial certificate.
function groupCertificates(certificates: Certificate[], period: string) {
  if (!Array.isArray(certificates)) return null;
  const byReference = new Map<string, Certificate[]>();
  for (const line of certificates) {
    if (line?.period !== period ||
      ![line.reference, line.payee_ref, line.income_type, line.form].every(value => typeof value === "string" && value.trim()) ||
      !Number.isSafeInteger(line.gross_satang) || line.gross_satang < 0 ||
      !Number.isSafeInteger(line.wht_satang) || line.wht_satang < 0) return null;
    const lines = byReference.get(line.reference);
    if (lines && lines[0].payee_ref !== line.payee_ref) return null;
    if (lines) lines.push(line);
    else byReference.set(line.reference, [line]);
  }
  return byReference;
}

function PrintCertificates({ filtered, th }: { filtered: boolean; th: boolean }) {
  const [notice, setNotice] = useState<"requested" | "unavailable">();
  function print() {
    // A normal return does not tell us whether a dialog appeared.
    flushSync(() => setNotice("requested"));
    try {
      window.print();
    } catch {
      setNotice("unavailable");
    }
  }
  return <>
    <button className="cl-btn" type="button" onClick={print} aria-describedby="withholding-scope">
      {filtered ? (th ? "พิมพ์เฉพาะที่ตรงกับการค้นหา" : "Print matching certificates") : (th ? "พิมพ์ทั้งหมด" : "Print all")}
    </button>
    {notice && <p role={notice === "unavailable" ? "alert" : "status"}>
      {notice === "unavailable"
        ? (th ? "เปิดหน้าต่างพิมพ์ไม่ได้" : "Cannot open the print dialog.")
        : (th ? "ส่งคำขอเปิดหน้าต่างพิมพ์" : "Print dialog requested.")}
      {" "}{th
        ? "หากแอปเดสก์ท็อปไม่แสดงหน้าต่างพิมพ์ ให้สอบถามผู้ดูแลระบบ เฉพาะในเบราว์เซอร์ที่รองรับการพิมพ์ ให้เลือกพิมพ์จากเมนูหรือกด Ctrl+P / Command+P"
        : "If no dialog appears in the desktop app, ask your administrator for help. In a browser that supports printing, try the Print menu or press Ctrl+P / Command+P."}
    </p>}
  </>;
}
