import { useLayoutEffect, useRef, useState, type ChangeEvent, type FormEvent } from "react";
import type { OCRScanResult } from "../../components/ai/streamClient";
import { ocrExpenseBody, unreadParts, unreadText, type ExpenseClaim } from "../../lib/expenseClaim";
import { AttachmentRejected, PHOTO_ACCEPT } from "../../lib/storageFilesApi";
import { useI18n } from "../../lib/i18n";
import { formatSatangTHB, parseSalesBahtInput } from "../../lib/money";

const FLAG_NAMES: Record<string, [string, string]> = {
  date: ["วันที่", "Date"], totalSatang: ["ยอดรวม", "Total"], taxId: ["เลขผู้เสียภาษี", "Tax ID"],
  subtotalSatang: ["ยอดก่อนภาษี", "Subtotal"], vatSatang: ["ภาษีมูลค่าเพิ่ม", "VAT"], whtSatang: ["ภาษีหัก ณ ที่จ่าย", "Withholding tax"],
  citizenId: ["เลขประจำตัวประชาชน", "Citizen ID"], hn: ["HN", "HN"], an: ["AN", "AN"],
};
type Flags = Record<string, string>;
type Scanned = {
  result: OCRScanResult; picture: string; flags: Flags | null;
  refusal?: { date: string; total: number; fields: Flags };
};
export type ReviewRefusal = (fields?: Flags) => void;

function validFlags(fields: Flags | undefined): fields is Flags {
  return !!fields && typeof fields === "object" && !Array.isArray(fields) && Object.entries(fields).every(([key, reason]) =>
    Object.hasOwn(FLAG_NAMES, key) && typeof reason === "string" && reason.trim());
}

/** Corrects a one-receipt claim before it is sent, or after it came back. A new photo is scanned first, as on the scan page. */
export function ExpenseEdit({ claim, saving, onSave, onCancel }: {
  claim: ExpenseClaim; saving: boolean; onSave: (body: ReturnType<typeof ocrExpenseBody>, onReview: ReviewRefusal) => void; onCancel: () => void;
}) {
  const th = useI18n().locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const [draft, setDraft] = useState({
    vendor: claim.vendor ?? "", spentOn: claim.lines[0].spent_on, total: formatSatangTHB(claim.total_satang).slice(1),
    category: claim.category ?? "", documentNo: claim.document_no ?? "",
  });
  const [scanning, setScanning] = useState(false);
  const pending = useRef<AbortController | null>(null);
  useLayoutEffect(() => () => pending.current?.abort(), []);
  const [scanned, setScanned] = useState<Scanned | null>(null);
  const [scanError, setScanError] = useState("");
  const [checked, setChecked] = useState<string[]>([]);
  const [showErrors, setShowErrors] = useState(false);

  const satang = parseSalesBahtInput(draft.total);
  const errors = {
    spentOn: draft.spentOn ? "" : tx("ใส่วันที่ในใบเสร็จ", "Enter the receipt date."),
    total: satang ? "" : tx("ใส่ยอดรวมมากกว่า 0 เช่น 1,250.50", "Enter a total above zero, e.g. 1,250.50."),
    category: draft.category.trim() ? "" : tx("ใส่คำบรรยาย", "Enter a description."),
  };
  const choose = async (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file || pending.current || saving) return;
    const task = new AbortController();
    pending.current = task;
    setScanning(true); setScanError(""); setScanned(null); setChecked([]);
    try {
      const [{ prepareAttachment, refusalText }, { scanOCR, SCAN_FAILED_TH }] = await Promise.all([
        import("../../components/ai/attachments"), import("../../components/ai/streamClient")]);
      try {
        const ready = await prepareAttachment(file, task.signal);
        if (task.signal.aborted) return;
        if (ready.kind !== "image") return setScanError(tx("เลือกรูปใบเสร็จหรือถ่ายรูปใหม่", "Choose a receipt photo or take a new one."));
        const result = await scanOCR({ image_base64: ready.original ?? ready.dataUrl, filename: ready.name, mode: "accounting", save_history: true });
        if (task.signal.aborted) return;
        const { field_flags = {} } = result;
        if (result.id) setScanned({ result, picture: result.receipt_image ?? ready.original ?? ready.dataUrl, flags: validFlags(field_flags) ? field_flags : null });
        else if (result.raw_text?.trim() === "") throw new AttachmentRejected("attachment_unreadable");
        else setScanError(th ? SCAN_FAILED_TH : "The photo could not be read. Try again.");
      } catch (err) {
        setScanError(refusalText(err, th) ?? (th ? SCAN_FAILED_TH : "The photo could not be read. Try again."));
      }
    } catch {
      setScanError(tx("เปิดตัวสแกนไม่ได้ ลองอีกครั้ง", "Could not open the scanner. Try again."));
    } finally {
      pending.current = null;
      if (!task.signal.aborted) setScanning(false);
    }
  };
  const unread = scanned ? unreadParts(scanned.result.fields) : [];
  // The server rechecks the amounts together. Its extra warnings apply only to the values it examined.
  const refusal = scanned?.refusal;
  const refused = refusal ? Object.entries(refusal.fields).filter(([key]) =>
    key === "date" ? refusal.date === draft.spentOn : !key.endsWith("Satang") || refusal.total === satang) : [];
  const flags = Object.entries({ ...scanned?.flags, ...Object.fromEntries(refused) });
  const confirmedFlags = flags.map(([key]) => key).filter(key => checked.includes(key));
  const compared = checked.includes("photo") && confirmedFlags.length === flags.length;
  const save = (e: FormEvent) => {
    e.preventDefault();
    if (saving || pending.current || scanning) return;
    setShowErrors(true);
    if (errors.spentOn || !satang || errors.category || (scanned && (!scanned.flags || !compared))) return;
    const scanId = scanned?.result.id ?? "";
    const date = draft.spentOn;
    onSave(ocrExpenseBody({
      claimNo: draft.documentNo.trim(), category: draft.category, vendor: draft.vendor, spentOn: date, totalSatang: satang,
      scanId, picture: scanned?.picture, confirmedFlags,
    }), fields => {
      // A corrected amount can trigger additional checks on the server.
      setChecked([]);
      setScanned(current => {
        if (!current || current.result.id !== scanId) return current;
        if (!validFlags(fields) || !Object.keys(fields).length) return { ...current, flags: null };
        return { ...current, refusal: { date, total: satang, fields: { ...Object.fromEntries(refused), ...fields } } };
      });
    });
  };
  const field = (key: keyof typeof draft, label: string, props: React.InputHTMLAttributes<HTMLInputElement> = {}) => {
    const error = showErrors && key in errors ? errors[key as keyof typeof errors] : "";
    return (
      <div className="grid min-w-0 gap-1">
        <label htmlFor={`edit-${key}`} className="cl-auth-label">{label}</label>
        <input id={`edit-${key}`} className="cl-input min-h-11 w-full min-w-0! text-base" value={draft[key]} readOnly={saving}
          aria-invalid={error ? true : undefined} aria-describedby={error ? `edit-${key}-error` : undefined}
          onChange={(e) => { setChecked([]); setDraft({ ...draft, [key]: e.target.value }); }} {...props} />
        {error && <p id={`edit-${key}-error`} role="alert" className="m-0 text-[var(--danger)]">{error}</p>}
      </div>
    );
  };
  const check = (key: string, label: string) => (
    <label key={key} className="flex min-h-11 items-center gap-3 [overflow-wrap:anywhere]">
      <input type="checkbox" className="size-5 shrink-0" data-testid={"edit-check-" + key} checked={checked.includes(key)}
        disabled={saving || scanning} onChange={e => {
          const tick = e.target.checked;
          setChecked(previous => tick ? [...previous, key] : previous.filter(k => k !== key));
        }} />
      <span>{label}</span>
    </label>
  );
  return (
    <form noValidate className="grid gap-3 border-t border-[var(--border)] pt-3" onSubmit={save} aria-label={tx("แก้ไขใบเสร็จ", "Correct the receipt")}>
      {field("vendor", tx("ผู้ขาย / ร้านค้า", "Seller"), { maxLength: 200 })}
      {field("spentOn", tx("วันที่ในใบเสร็จ", "Receipt date"), { type: "date" })}
      {field("total", tx("ยอดรวม (บาท)", "Total (baht)"), { inputMode: "decimal" })}
      {field("category", tx("คำบรรยาย", "Description"), { maxLength: 120 })}
      {field("documentNo", tx("เลขที่เอกสาร (ถ้ามี)", "Document number (if any)"), { maxLength: 64 })}
      <div className="grid gap-2">
        <label className={`cl-btn min-h-11 w-full! justify-center! focus-within:outline-2${unread.length ? " cl-btn-primary" : ""}`}>
          {scanning ? tx("กำลังอ่านรูป…", "Reading the photo…") : claim.has_picture || scanned ? tx("เปลี่ยนรูปใบเสร็จ", "Replace the photo") : tx("เพิ่มรูปใบเสร็จ", "Add a photo")}
          <input type="file" accept={PHOTO_ACCEPT} className="sr-only" disabled={scanning || saving} data-testid="edit-picture" onChange={choose} />
        </label>
        <label className="cl-btn min-h-11 w-full! justify-center! focus-within:outline-2">
          {tx("ถ่ายรูปใบเสร็จ", "Take a receipt photo")}
          <input type="file" accept="image/*" capture="environment" className="sr-only" disabled={scanning || saving} data-testid="edit-camera" onChange={choose} />
        </label>
        {scanError && <p role="alert" className="cl-auth-alert m-0">{scanError}</p>}
        {scanned && <>
          <img src={scanned.picture} alt={tx("รูปใหม่", "New photo")} className="max-h-80 w-full rounded-lg object-contain" />
          {unread.length > 0 && <p role="alert" className="cl-auth-alert m-0">{unreadText(unread, th)}</p>}
          {!scanned.flags ? <p role="alert">{tx("ตรวจคำเตือนจากรูปไม่ได้ กรุณาเลือกรูปใหม่", "Could not verify the scan warnings. Choose another photo.")}</p> : <>
            {refused.length > 0 && <p role="alert" className="m-0">{tx("ยังไม่ได้บันทึก กรุณาตรวจคำเตือนเพิ่มเติม", "Changes were not saved. Review the additional warnings.")}</p>}
            {flags.map(([key, reason]) => check(key, [
              tx(...FLAG_NAMES[key]), key === "date" ? draft.spentOn : key === "totalSatang" && satang ? formatSatangTHB(satang) : "", reason,
              key === "date" || key === "totalSatang"
                ? tx("เทียบกับรูปแล้ว ข้อมูลที่กรอกถูกต้อง", "I checked the entered value against the photo.")
                : tx("รับทราบคำเตือนแล้ว ข้อมูลนี้ไม่บันทึกแยกในใบเบิก", "I acknowledge this warning. This is not a separate field on the claim."),
            ].filter(Boolean).join(" · ")))}
            {check("photo", tx("เทียบยอดเงิน วันที่ และร้านกับรูปใหม่แล้ว", "I compared the total, date and seller with the new photo."))}
            {showErrors && !compared && <p role="alert" className="m-0 text-[var(--danger)]">{flags.length
              ? tx("เทียบกับรูปและทำเครื่องหมายให้ครบทุกช่องก่อนบันทึก", "Check the photo and tick each box before saving.")
              : tx("เทียบกับรูปแล้วติ๊กช่องนี้ก่อนบันทึก", "Compare with the photo and tick the box first.")}</p>}
          </>}
        </>}
      </div>
      <button type="submit" className="cl-btn cl-btn-primary min-h-[52px]! w-full! justify-center!" aria-disabled={saving || scanning}>
        {saving ? tx("กำลังบันทึก…", "Saving…") : tx("บันทึกการแก้ไข", "Save changes")}
      </button>
      <button type="button" className="cl-btn min-h-11 w-full! justify-center!" disabled={saving} onClick={() => { pending.current?.abort(); onCancel(); }}>{tx("ย้อนกลับ", "Back")}</button>
    </form>
  );
}
