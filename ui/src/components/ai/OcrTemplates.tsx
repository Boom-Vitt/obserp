import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, Trash2, X } from "lucide-react";
import { useId, useRef, useState } from "react";
import { workspaceFetch } from "../../lib/workspaceFetch";
import { fetchJSON, notifyUnauthorized } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { formatSatangTHB } from "../../lib/money";
import { saveKbDraft } from "../../lib/kbManage";
import type { OCRScanResult } from "./streamClient";
import "../../styles/openbot-composer.css";

type Field = { key: string; label: string; type?: string };
export interface OutputTemplate {
  id: string;
  name: string;
  fields: Field[];
  format: "table" | "json" | "markdown";
  builtin?: boolean;
}

const endpoint = "/api/v2/ai/ocr/templates";
const queryKey = ["ai", "ocr", "templates"];
function builtin(id: string, name: string, keys: string, labels: string): OutputTemplate {
  const titles = labels.split("|");
  const fields = keys.split(" ").map((key, i) => ({
    key, label: titles[i], type: key === "date" || key === "due_date" ? "date" : undefined,
  }));
  return { id, name, format: "table", builtin: true, fields };
}
export const templates = [
  builtin(
    "receipt",
    "ใบเสร็จ / ใบกำกับภาษี",
    "vendor tax_id invoice_no date subtotal vat total",
    "ผู้ขาย|เลขผู้เสียภาษี|เลขที่ใบกำกับภาษี|วันที่|ยอดก่อนภาษี|ภาษีมูลค่าเพิ่ม|ยอดรวม",
  ),
  builtin(
    "contact",
    "นามบัตร / รายชื่อผู้ติดต่อ",
    "full_name company role phone email address",
    "ชื่อเต็ม|บริษัท|ตำแหน่ง|โทรศัพท์|อีเมล|ที่อยู่",
  ),
  builtin(
    "order",
    "ใบแจ้งหนี้ / ใบสั่งซื้อ",
    "doc_no issuer due_date line_items grand_total",
    "เลขที่เอกสาร|ผู้ออกเอกสาร|วันครบกำหนด|รายการ|ยอดรวมสุทธิ",
  ),
  builtin(
    "summary",
    "สรุปเอกสารทั่วไป",
    "title doc_type date key_points action_items",
    "ชื่อเรื่อง|ประเภทเอกสาร|วันที่|ประเด็นสำคัญ|สิ่งที่ต้องทำ",
  ),
];
const englishNames = ["Receipt / Tax invoice", "Business card / Contacts", "Invoice / Purchase order", "Document summary"];

export function TemplatePicker({ value, onChange }: { value: OutputTemplate; onChange: (value: OutputTemplate) => void }) {
  const th = useI18n().locale === "th";
  const client = useQueryClient();
  const { data } = useQuery({
    queryKey,
    queryFn: async () => {
      const response = await fetchJSON<{ items: OutputTemplate[] }>(endpoint);
      return response.items?.filter((item) => !item.builtin) ?? [];
    },
    retry: false,
  });
  type Draft = Omit<OutputTemplate, "id">;
  const [draft, setDraft] = useState<Draft>();
  const hintId = useId();
  const sending = useRef(false);
  function validationMessage(input: Draft) {
    if (!input.name.trim()) return th ? "กรอกชื่อเทมเพลตเพื่อบันทึก" : "Enter a template name to save.";
    if (input.name.length > 80) return th ? "ชื่อเทมเพลตยาวได้ไม่เกิน 80 ตัว" : "Use up to 80 characters for the template name.";
    if (!input.fields.length || input.fields.length > 30) return th ? "ระบุ 1–30 ช่อง" : "Use 1–30 fields.";
    if (!["table", "json", "markdown"].includes(input.format)) return th ? "เลือกรูปแบบ" : "Choose a format.";
    const seen = new Set<string>();
    for (const [i, { key, label }] of input.fields.entries()) {
      const n = i + 1;
      if (!key.trim()) return th ? `กรอกคีย์ ${n}` : `Enter field key ${n}.`;
      if (!/^[\p{L}_][\p{L}\p{M}0-9_-]{0,63}$/u.test(key))
        return th ? `แก้รูปแบบคีย์ ${n} เช่น order_no` : `Field key ${n} has an invalid format. Try order_no.`;
      if (seen.has(key)) return th ? `คีย์ ${n} ซ้ำกับช่องก่อนหน้า ให้ใช้คีย์อื่น` : `Field key ${n} is already used. Choose another key.`;
      seen.add(key);
      if (!label.trim()) return th ? `กรอกป้ายชื่อ ${n}` : `Enter field label ${n}.`;
      if (label.length > 120) return th ? `ป้ายชื่อ ${n} ยาวได้ไม่เกิน 120 ตัว` : `Use up to 120 characters for field label ${n}.`;
    }
  }
  const issue = draft && validationMessage(draft);
  const list = [...templates, ...(data ?? [])];
  const save = useMutation({
    mutationFn: async (input: Draft) => {
      const { item } = await fetchJSON<{ item: OutputTemplate }>(endpoint, { method: "POST", body: JSON.stringify(input) });
      if (!item?.id?.trim() || !item.name || !Array.isArray(item.fields) || validationMessage(item))
        throw new Error("Invalid saved template");
      return item;
    },
    onSuccess: (item) => {
      client.setQueryData(queryKey, [...(data ?? []), item]);
      onChange(item);
      setDraft(undefined);
    },
    onSettled: () => { sending.current = false; },
  });
  const remove = useMutation({
    mutationFn: async (id: string) => {
      const response = await workspaceFetch(endpoint + "/" + encodeURIComponent(id), { method: "DELETE" });
      if (response.status === 401) notifyUnauthorized();
      if (!response.ok) throw new Error("Template deletion failed");
    },
    onSuccess: (_, id) => {
      client.setQueryData(
        queryKey,
        data?.filter((item) => item.id !== id),
      );
      onChange(templates[0]);
    },
  });
  const failed = save.isError && save.variables === draft;
  let status = issue;
  if (save.isPending) status = th ? "กำลังบันทึกเทมเพลต…" : "Saving template…";
  else if (save.isSuccess && save.data.id === value.id) status = th ? "บันทึกเทมเพลตแล้ว" : "Template saved and selected.";
  else if (draft && !issue && !failed) status = th ? "พร้อมบันทึกเทมเพลต" : "Ready to save.";
  function edit(index: number, field: Field) {
    if (draft) setDraft({ ...draft, fields: draft.fields.map((f, i) => (i === index ? field : f)) });
  }
  return (
    <section className="ob-template">
      <div className="ob-actions">
        <label>
          {th ? "เทมเพลตผลลัพธ์" : "Output template"}
          <select
            data-testid="ocr-template"
            className="cl-input"
            value={value.id}
            disabled={save.isPending || remove.isPending}
            onChange={(e) => {
              save.reset();
              onChange(list.find((item) => item.id === e.target.value) ?? templates[0]);
            }}
          >
            {list.map((item, i) => (
              <option key={item.id} value={item.id}>
                {th ? item.name : (englishNames[i] ?? item.name)}
              </option>
            ))}
          </select>
        </label>
        {!value.builtin && (
          <button
            type="button"
            className="cl-btn"
            data-testid="template-delete"
            disabled={remove.isPending}
            onClick={() => remove.mutate(value.id)}
          >
            <Trash2 size={15} />
            {th ? "ลบ" : "Delete"}
          </button>
        )}
        {!draft && (
          <button
            type="button"
            data-testid="ocr-template-new"
            className="cl-btn"
            onClick={() => {
              save.reset();
              setDraft({ name: "", fields: [{ key: "", label: "" }], format: "table" });
            }}
          >
            <Plus size={15} />
            {th ? "สร้างเทมเพลตเอง" : "Create template"}
          </button>
        )}
      </div>
      {draft && (
        <fieldset className="ob-builder" disabled={save.isPending}>
          <label>
            {th ? "ชื่อเทมเพลต (ไม่เกิน 80 ตัว)" : "Template name (up to 80 characters)"}
            <input
              className="cl-input"
              aria-required="true"
              maxLength={80}
              data-testid="template-name"
              value={draft.name}
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            />
          </label>
          <p id={`${hintId}-keys`}>
            {th
              ? "ระบุ 1–30 ช่อง แต่ละช่องต้องมีป้ายชื่อ (ไม่เกิน 120 ตัว) และคีย์ที่ไม่ซ้ำกัน (ไม่เกิน 64 ตัว) เริ่มคีย์ด้วยตัวอักษรหรือ _ ถัดไปใช้ตัวอักษร สระ วรรณยุกต์ 0–9 _ หรือ - ได้"
              : "Use 1–30 fields, each with a label (up to 120 characters) and a unique key (up to 64). Start keys with a letter or _ then use letters, combining marks, 0–9, _ or -."}
          </p>
          {draft.fields.map((field, i) => (
            <div key={i} className="ob-field items-end [&>label]:min-w-0!">
              <label>
                {(th ? "คีย์ " : "Field key ") + (i + 1)}
                <input
                  className="cl-input"
                  placeholder="order_no"
                  aria-required="true"
                  aria-describedby={`${hintId}-keys`}
                  data-testid={`template-key-${i}`}
                  value={field.key}
                  maxLength={64}
                  onChange={(e) => edit(i, { ...field, key: e.target.value })}
                />
              </label>
              <label>
                {(th ? "ป้ายชื่อ " : "Field label ") + (i + 1)}
                <input
                  className="cl-input"
                  placeholder={th ? "เลขที่" : "Order number"}
                  aria-required="true"
                  maxLength={120}
                  data-testid={`template-label-${i}`}
                  value={field.label}
                  onChange={(e) => edit(i, { ...field, label: e.target.value })}
                />
              </label>
              <button
                type="button"
                className="cl-btn"
                aria-label={(th ? "ลบช่อง " : "Remove field ") + (i + 1)}
                data-testid={`template-remove-${i}`}
                disabled={draft.fields.length === 1}
                onClick={() => setDraft({ ...draft, fields: draft.fields.filter((_, n) => n !== i) })}
              >
                <X size={14} />
              </button>
            </div>
          ))}
          <div className="ob-actions">
            <button
              type="button"
              className="cl-btn"
              data-testid="template-add"
              disabled={draft.fields.length >= 30}
              onClick={() => setDraft({ ...draft, fields: [...draft.fields, { key: "", label: "" }] })}
            >
              {th ? "เพิ่มช่อง" : "Add field"}
            </button>
            <label>
              {th ? "รูปแบบ" : "Format"}
              <select
                className="cl-input"
                data-testid="template-format"
                value={draft.format}
                onChange={(e) => setDraft({ ...draft, format: e.target.value as OutputTemplate["format"] })}
              >
                <option value="table">{th ? "ตาราง" : "Table"}</option>
                <option value="json">JSON</option>
                <option value="markdown">Markdown</option>
              </select>
            </label>
            <button type="button" className="cl-btn" onClick={() => setDraft(undefined)}>
              {th ? "ยกเลิก" : "Cancel"}
            </button>
            <button
              type="button"
              className="cl-btn cl-btn-primary"
              data-testid="template-save"
              aria-describedby={hintId}
              disabled={!!issue || save.isPending}
              onClick={() => {
                if (issue || sending.current) return;
                sending.current = true;
                save.mutate(draft);
              }}
            >
              {th ? "บันทึกเทมเพลต" : "Save template"}
            </button>
          </div>
        </fieldset>
      )}
      <span id={hintId} role="status">{status}</span>
      {failed && <span role="alert">{th ? "บันทึกเทมเพลตไม่สำเร็จ ตรวจสอบข้อมูลแล้วลองอีกครั้ง" : "Could not save the template. Check the fields and try again."}</span>}
      {remove.isError && <span role="alert">{th ? "แก้ไขเทมเพลตไม่สำเร็จ" : "Could not update templates."}</span>}
    </section>
  );
}

export function OfficeScanNotice({ filename }: { filename: string }) {
  const th = useI18n().locale === "th";
  if (!/\.(docx|xlsx)$/i.test(filename)) return null;
  return <p role="note" className="cl-auth-alert text-sm" data-testid="ocr-office-notice">
    {th ? "Word และ Excel อ่านเฉพาะข้อความและข้อมูลในเซลล์ หากมีรูปแทรก ให้สแกนรูปแยกและตรวจเทียบกับต้นฉบับ"
      : "Word and Excel scans read only text and cell values. Scan embedded images separately and check the original."}
  </p>;
}

// A table cell left blank by the server is deliberate. Never revive a
// heading or an arbitrary record from the independent receipt reader.
export function scanForReview(result: OCRScanResult): OCRScanResult {
  if (!result.extracted_fields?.some(row => "source" in row && row.source === "table")) return result;
  return { ...result, fields: { currency: result.fields?.currency } };
}

function extracted(result: OCRScanResult, template: OutputTemplate) {
  const f = result.fields ?? {};
  const money = (v?: number | null) => (v == null ? "" : formatSatangTHB(v).replace(/[฿,]/g, ""));
  const legacy: Record<string, unknown> = {
    ...f,
    tax_id: f.taxId,
    invoice_no: f.documentNumber,
    doc_no: f.documentNumber,
    subtotal: money(f.subtotalSatang),
    vat: money(f.vatSatang),
    total: money(f.totalSatang),
    grand_total: money(f.totalSatang),
    line_items: f.lineItems,
  };
  return Object.fromEntries(
    template.fields.map(({ key }) => {
      const value = result.extracted_fields?.find((field) => field.key === key)?.value;
      return [key, value || (Object.hasOwn(legacy, key) ? (legacy[key] ?? "") : "")];
    }),
  );
}

function emptyOutputValue(value: unknown) {
  if (value == null) return true;
  if (typeof value === "string") return !value.trim();
  if (Array.isArray(value)) return value.length === 0;
  return typeof value === "object" && Object.keys(value).length === 0;
}

function parseOutput(raw: string, template: OutputTemplate): Record<string, unknown> | null {
  try {
    const data = JSON.parse(raw);
    if (data && typeof data === "object" && !Array.isArray(data) && template.fields.every((f) => Object.hasOwn(data, f.key))) return data;
  } catch {
    /* Keep the last keystroke while JSON is incomplete. */
  }
  return null;
}

export type OutputDraft = { typed: string; jsonView: boolean };

export function OutputEditor({
  result,
  template,
  resultModeLabel,
  onChat,
  differsFromReview,
  onReceiptEdit,
  receiptValues,
  draft,
  onDraft,
}: {
  result: OCRScanResult;
  template: OutputTemplate;
  resultModeLabel?: string;
  onChat: (value: string) => void;
  differsFromReview?: (key: string, value: string) => boolean;
  onReceiptEdit?: (changes: Record<string, string> | null) => void;
  receiptValues?: Record<string, string>;
  draft?: OutputDraft;
  onDraft?: (value: OutputDraft) => void;
}) {
  const th = useI18n().locale === "th";
  const [typed, setRaw] = useState(() => draft?.typed ?? JSON.stringify(extracted(result, template), null, 2));
  const [jsonView, setJsonView] = useState(draft?.jsonView ?? template.format === "json");
  const [notice, setNotice] = useState("");
  const lastValid = useRef<Record<string, unknown> | null>(null);
  const beforeIncomplete = useRef<Record<string, unknown> | null>(null);
  const data = parseOutput(typed, template);
  const valid = !!data && (!receiptValues || Object.keys(receiptValues).every(key => typeof data[key] === "string"));
  // Keep unfinished JSON exactly as typed. Copies, the table and the claim use the same corrected values.
  const sync = valid && receiptValues && Object.keys(receiptValues).some(key => data![key] !== receiptValues[key]);
  const parsed = sync ? { ...data, ...receiptValues } : data ?? {};
  const raw = sync ? JSON.stringify(parsed, null, 2) : typed;
  function edit(value: string) {
    setRaw(value);
    onDraft?.({ typed: value, jsonView });
    save.reset();
    setNotice("");
    if (!onReceiptEdit) return;
    const updated = parseOutput(value, template);
    // Keep the last displayed values through syntax and type errors. JSON numbers may round.
    const keys = ["vendor", "invoice_no", "date", "total"];
    if (!updated || keys.some(key => typeof updated[key] !== "string")) {
      if (valid) beforeIncomplete.current = parsed;
      return onReceiptEdit(null);
    }
    const previous = valid ? parsed : beforeIncomplete.current ?? lastValid.current ?? extracted(result, template);
    beforeIncomplete.current = null;
    lastValid.current = updated;
    onReceiptEdit(Object.fromEntries(keys.filter(key => updated[key] !== previous[key]).map(key => [key, updated[key] as string])));
  }
  const rows = template.fields.map(({ key, label }) => {
    const value = parsed[key];
    return [label, typeof value === "string" ? value : JSON.stringify(value ?? "")];
  });
  // History has no template ID. A custom template can share a built-in name.
  const recordedName = result.template_name?.trim();
  const builtinIndex = templates.findIndex(t => t.name === template.name && t.fields.length === template.fields.length &&
    t.fields.every(({ key, label }, i) => key === template.fields[i].key && label === template.fields[i].label));
  const templateLabel = th ? template.name : englishNames[builtinIndex] ?? template.name;
  const matchesRecorded = recordedName && (recordedName === template.name.trim() || recordedName === englishNames[builtinIndex]);
  const differences = valid && differsFromReview
    ? template.fields
        .filter(({ key }, i) => differsFromReview(key, rows[i][1]))
        .map(({ key, label }) => (jsonView || !th ? `${label} (${key})` : label))
    : [];
  // Spreadsheet applications may treat pasted document text as formulas.
  const table = rows.map((row) => row.map((cell) => cell.replace(/[\t\r\n]+/g, " ").replace(/^(?=\s*[=+@-])/, "'")).join("\t")).join("\n");
  const markdown = [
    "| Field | Value |",
    "| --- | --- |",
    ...rows.map((row) => "| " + row.map((cell) => cell.replaceAll("|", "\\|").replaceAll("\n", " ")).join(" | ") + " |"),
  ].join("\n");
  const output = template.format === "markdown" ? markdown : template.format === "json" ? raw : table;
  const save = useMutation({ mutationFn: () => saveKbDraft(template.name, output, ["ocr"]) });
  const copy = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setNotice(th ? "คัดลอกแล้ว" : "Copied");
    } catch {
      setNotice(th ? "คัดลอกไม่ได้" : "Could not copy.");
    }
  };
  return (
    <section className="ob-template" data-testid="output-editor">
      <div className="ob-actions">
        {resultModeLabel ? (
          <strong data-testid="ocr-result-context" className="[overflow-wrap:anywhere]">
            {th ? "ผลสแกนที่เปิดอยู่" : "Opened scan"} · {resultModeLabel} ·{" "}
            {recordedName && !matchesRecorded && <>{th ? "เทมเพลตที่บันทึกไว้" : "Recorded template"} · {recordedName} · </>}
            {matchesRecorded ? (th ? "เทมเพลต" : "Template") : (th ? "เทมเพลตที่ใช้แก้ไข" : "Editor template")} · {templateLabel}
          </strong>
        ) : <strong>{template.name}</strong>}
        <button
          type="button"
          className="cl-btn"
          data-testid="output-view"
          aria-pressed={jsonView}
          disabled={!valid}
          onClick={() => {
            setJsonView(!jsonView);
            onDraft?.({ typed: raw, jsonView: !jsonView });
          }}
        >
          {jsonView ? (th ? "ตาราง" : "Table") : "JSON"}
        </button>
      </div>
      {resultModeLabel && result.raw_text?.trim() && valid && rows.length > 0 && template.fields.every(({ key }) => emptyOutputValue(parsed[key])) && (
        <p role="status" data-testid="ocr-empty-output" className="text-sm">
          {th
            ? "อ่านข้อความได้ แต่ช่องในเทมเพลตยังว่างทุกช่อง ตรวจข้อความที่อ่านได้แล้วกรอกข้อมูล หรือเลือกเทมเพลตที่ตรงกับเอกสารแล้วสแกนใหม่"
            : "The scan found text, but all template fields are empty. Check the transcript and fill in the fields, or choose a matching template and scan again."}
        </p>
      )}
      <p className="text-xs">
        {onReceiptEdit ? th
          ? "ผู้ขาย เลขที่ วันที่ และยอดรวมใช้ค่าเดียวกับใบเบิก "
          : "Seller, receipt number, date and total match your claim. "
          : th
          ? "การแก้ตารางหรือ JSON ใช้กับการคัดลอก ส่งไปแชท และบันทึกร่างในคลังความรู้เท่านั้น "
          : "Table and JSON edits apply only to copies, chat and knowledge base drafts. "}
        {differsFromReview
          ? th
            ? "หากต้องการบันทึกเอกสารดิจิทัลหรือใบเบิก ให้แก้ข้อมูลบัญชีด้านล่าง ร่างเก็บชั่วคราวในหน้านี้ ปิดแท็บแล้วจะหาย"
            : "Edit the accounting fields below for digital records or expenses. Drafts are temporary and disappear when you close this tab."
          : th ? "เอกสารดิจิทัลจะบันทึกเป็นฉบับร่างจากผลสแกนเดิม" : "Digital drafts use the original scan."}
      </p>
      {jsonView ? (
        <textarea
          className="cl-input"
          rows={7}
          aria-label="JSON"
          data-testid="output-json"
          value={raw}
          onChange={(e) => edit(e.target.value)}
        />
      ) : (
        <table>
          <tbody>
            {template.fields.map(({ key, label }, i) => (
              <tr key={key}>
                <th scope="row">{label}</th>
                <td>
                  <input
                    className="cl-input"
                    aria-label={label}
                    data-testid={`output-${key}`}
                    value={rows[i][1]}
                    onChange={(e) => edit(JSON.stringify({ ...parsed, [key]: e.target.value }, null, 2))}
                  />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {!valid && <span role="alert">{th ? "ตรวจ JSON และคีย์ให้ครบ" : "Check the JSON and required keys."}</span>}
      {differences.length > 0 && (
        <p role="status" className="text-xs font-semibold text-[var(--warn)] [overflow-wrap:anywhere]" data-testid="ocr-output-difference">
          {th
            ? `เทมเพลตกับข้อมูลบัญชีต่างกันในช่อง ${differences.join(", ")} ตรวจและแก้แต่ละส่วนแยกกัน`
            : `Template and accounting values differ for ${differences.join(", ")}. Check and edit each section separately.`}
        </p>
      )}
      <div className="ob-actions">
        <button type="button" className="cl-btn" data-testid="copy-json" disabled={!valid} onClick={() => void copy(raw)}>
          {th ? "คัดลอก JSON" : "Copy JSON"}
        </button>
        <button type="button" className="cl-btn" data-testid="copy-table" disabled={!valid} onClick={() => void copy(table)}>
          {th ? "คัดลอกตาราง" : "Copy table"}
        </button>
        <button type="button" className="cl-btn" data-testid="output-chat" disabled={!valid} onClick={() => onChat(output)}>
          {th ? "ส่งไปแชท" : "Send to chat"}
        </button>
        <button
          type="button"
          className="cl-btn"
          data-testid="output-kb"
          disabled={!valid || save.isPending || save.isSuccess}
          onClick={() => save.mutate()}
        >
          {th ? "บันทึกเข้าคลังความรู้" : "Save to KB"}
        </button>
      </div>
      <span role="status">
        {save.isError
          ? th
            ? "บันทึกไม่สำเร็จ"
            : "Could not save."
          : save.isSuccess
            ? th
              ? "บันทึกฉบับร่างแล้ว"
              : "Draft saved"
            : notice}
      </span>
    </section>
  );
}
