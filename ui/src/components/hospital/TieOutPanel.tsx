import { fitFigure } from "../../lib/fitFigure";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { EntitySummary, IngestResult } from "../../lib/hospitalApi";
import { useAccess } from "../AuthGate";
import { useRecordView } from "../RecordView";
import type { SampleMessage } from "./fixtures";
import type { Source } from "./source";
import { entityName, fmtBaht, fmtDate, PAYER_LABEL, Status, useTx, type Bilingual } from "./ui";

export interface IngestLogEntry {
  seq: number;
  source: Source;
  data: IngestResult;
}

const STATUS_LABEL: Record<NonNullable<EntitySummary["status"]>, Bilingual> = {
  LIVE: { th: "ใช้งานจริง", en: "Live" },
  PRE_OPENING: { th: "ก่อนเปิดบริการ", en: "Pre-opening" },
};

const count = (n: number) => n.toLocaleString("en-US");

type Ingest = (draft: () => string | null) => Promise<"refused" | undefined>;
type Review = { id: number; replay: boolean; revision: number };
// What a waiting send reads: the mounted editor's draft, a new id for every new draft, emptied once the editor goes.
type Draft = { id: number; text: string | null; reset: (() => void) | null; review?: Review };

// Outside the component on purpose: the reader and the continuation close over the holder and the draft id only.
// Made in a render they would share its scope, which holds the raw text after the editor goes (T3 fix r6).
function sendDraft(holder: Draft, onIngest: Ingest) {
  const id = holder.id;
  return onIngest(() => (holder.id === id ? holder.text : null)).then((result) => {
    // A refused message may carry patient details the role may not post: the editor goes back to the sample,
    // but only if it still shows the draft the refusal answers. A newer draft or another sample stays.
    if (result === "refused" && holder.id === id) holder.reset?.();
  });
}

export function TieOutPanel({
  entity,
  entities,
  samples = [],
  asOf,
  loadedSample,
  log,
  onIngest,
  isPending,
  error,
}: {
  entity: EntitySummary;
  entities: EntitySummary[];
  samples?: SampleMessage[];
  asOf: string;
  /** The overview as loaded now, read from the query cache each time the editor is filled; null when gone. */
  // The props are only as new as the last render: a refresh lands in the cache a macrotask or more before it
  // renders, and a copy kept from an older render is a whole refresh behind (T3 fix r8).
  loadedSample: () => SampleMessage[] | undefined | null;
  log: IngestLogEntry[];
  /** Omitted when the role cannot post: the send buttons are hidden. */
  // Gets a reader of the draft, not its text: the text stays in the editor until the send goes out (T3 fix r5).
  onIngest?: Ingest;
  isPending: boolean;
  error: string | null;
}) {
  const { th, tx, pick } = useTx();
  const access = useAccess();
  const writable = !!onIngest;
  // The route keys this editor by provenance. Read the same cache without starting another request.
  const cache = useQueryClient();
  const overviewNow = () => cache.getQueryState<{ source: Source } | null>(["hospital", "overview"]);
  const overview = overviewNow();
  const source = overview?.data?.source;
  const revision = overview?.dataUpdateCount;
  const [sampleId, setSampleId] = useState(samples[0]?.id ?? "charge");
  // The chosen sample's id, never its text: the text is read when the editor is filled.
  const chosen = useRef(samples[0]?.id ?? "charge");
  const sampleNow = (id: string) => {
    const list = loadedSample() ?? [];
    return (list.find((s) => s.id === id) ?? list[0])?.hl7 ?? "";
  };
  // The draft lives only in the box's DOM node and the holder, never in React state or props: React keeps an
  // earlier render's props and state until it renders again, so erasing must not wait for a render (T3 fix r7).
  const box = useRef<HTMLTextAreaElement>(null);
  const editor = useRef<HTMLDetailsElement>(null);
  const reviewRef = useRef<HTMLElement>(null);
  const [review, setReview] = useState<Review | null>(null);
  const [blank, setBlank] = useState(!samples.length);
  // Only whether the editor's message has gone out: no second copy of the raw text is kept (T3 fix r4).
  const [sentOnce, setSentOnce] = useState(false);
  const draft = useRef<Draft>({ id: 0, text: null, reset: null });
  const edited = useRef(false);
  const heading = useRef<HTMLHeadingElement>(null);
  const returnFocus = useRef(false);
  const [notice, setNotice] = useState<"expired" | "cleared" | null>(null);
  const cancelReview = () => {
    draft.current.review = undefined;
    setReview(null);
  };
  const expireReview = () => {
    if (!draft.current.review) return;
    cancelReview();
    setNotice("expired");
  };
  const replace = (text: string, reason: "edit" | "sample" | "reset" = "reset") => {
    const holder = draft.current;
    cancelReview();
    setNotice(reason === "reset" && edited.current ? "cleared" : null);
    edited.current = reason === "edit";
    holder.id += 1;
    holder.text = text;
    if (box.current && box.current.value !== text) box.current.value = text;
    setBlank(!text.trim());
    setSentOnce(false);
  };
  useLayoutEffect(() => {
    const holder = draft.current;
    const node = box.current!;
    // A new view or authorization also revokes any reader waiting offline.
    chosen.current = samples[0]?.id ?? "charge";
    setSampleId(chosen.current);
    replace(samples[0]?.hl7 ?? "");
    return () => {
      holder.id += 1;
      holder.text = null;
      holder.review = undefined;
      holder.reset = null;
      node.value = "";
    };
  }, [entity.id, source, access, writable]);
  useLayoutEffect(expireReview, [asOf, isPending]);
  useLayoutEffect(() => {
    if (!review) {
      const active = document.activeElement;
      if (returnFocus.current && (active === document.body || !document.contains(active))) heading.current?.focus();
      returnFocus.current = false;
      return;
    }
    if (review !== draft.current.review) return;
    if (review.revision !== revision) expireReview();
    else reviewRef.current?.focus();
  }, [review, revision]);
  useEffect(() => {
    draft.current.reset = () => replace(sampleNow(chosen.current));
  });
  const entityRec = useRecordView<EntitySummary>((e) => [
    { label: tx("กิจการ", "Entity"), value: entityName(e, th) },
    ...(e.beds ? [{ label: tx("เตียง", "Beds"), value: e.beds }] : []),
    { label: tx("รายได้ไม่รวม VAT", "Revenue ex-VAT"), value: fmtBaht(e.revenue_satang) },
    { label: tx("HIS ล่าสุด", "Latest HIS"), value: fmtBaht(e.tie_out.his_net_satang) },
    { label: tx("ส่วนต่าง", "Variance"), value: fmtBaht(e.tie_out.diff_satang) },
    { label: tx("ข้อความ", "Messages"), value: count(e.tie_out.messages_posted) },
    { label: tx("สถานะ", "Status"), value: pick(STATUS_LABEL[e.status ?? "LIVE"]) },
  ]);

  const startReview = (replay: boolean) => {
    if (!onIngest || !source || isPending || blank || (replay && !sentOnce)) return;
    // A refresh with identical data can advance the cache without rendering the page.
    const now = overviewNow();
    if (now?.data?.source !== source) return;
    const holder = draft.current;
    holder.review = { id: holder.id, replay, revision: now.dataUpdateCount };
    setNotice(null);
    setReview(holder.review);
  };
  const confirm = () => {
    const holder = draft.current;
    if (!review || holder.review !== review || holder.id !== review.id) return;
    cancelReview(); // Consume synchronously, including a second click before React renders.
    const now = overviewNow();
    if (!onIngest || isPending || !source || now?.data?.source !== source || now.dataUpdateCount !== review.revision) {
      setNotice("expired");
      return;
    }
    setSentOnce(true);
    void sendDraft(holder, onIngest);
  };

  const t = entity.tie_out;
  const off = !t.tied || t.diff_satang !== 0 || t.his_net_satang !== t.erp_gl_satang
    || t.by_payer.some((p) => p.diff_satang !== 0 || p.his_satang !== p.gl_satang);
  const empty = t.messages_posted === 0 && t.his_net_satang === 0 && t.erp_gl_satang === 0;
  const day = fmtDate(t.business_date, th);
  const wip = entity.ipd_wip;

  return (
    <div className="hx-split">
      {entityRec.view}
      <div className="hx-stack">
        <section className="hx-block" aria-labelledby="hx-tieout-h">
          <h2 id="hx-tieout-h" className="hx-h2">
            {tx(`กระทบยอด HIS กับบัญชีแยกประเภท ประจำวันที่ ${day}`, `HIS to general ledger tie-out for ${day}`)}
          </h2>
          <div className="hx-variance">
            <div>
              <div ref={fitFigure} className={`hx-variance-figure tabular-nums${off ? " is-off" : ""}`} data-testid="tieout-variance">
                {fmtBaht(t.diff_satang)}
              </div>
              <Status tone={off ? "crit" : empty ? "info" : "ok"}>
                {off
                  ? tx("ยอดไม่ตรงกัน ตรวจสอบก่อนปิดวัน", "Totals differ. Investigate before closing the day.")
                  : empty
                    ? tx("ยังไม่มีข้อความ HIS ที่ลงบัญชีในวันนี้", "No HIS messages posted for this day")
                    : tx("ยอด HIS ตรงกับ GL พอดี", "HIS and GL agree exactly")}
              </Status>
            </div>
            <ul className="hx-facts">
              <li>
                <strong className="tabular-nums">{count(t.messages_posted)}</strong>
                {tx("ข้อความจาก HIS", "HIS messages")}
              </li>
              <li>
                <strong className="tabular-nums">{count(t.duplicates_ignored)}</strong>
                {tx("ข้อความซ้ำที่ระบบกันไว้", "duplicates ignored")}
              </li>
              <li>
                <strong className="tabular-nums">{count(t.messages_rejected)}</strong>
                {tx("ข้อความที่ถูกปฏิเสธ", "messages rejected")}
              </li>
            </ul>
          </div>
          <div className="hx-scroll">
            <table className="hx-statement">
              <thead>
                <tr>
                  <th scope="col">{tx("ผู้ชำระ", "Payer")}</th>
                  <th scope="col" className="hx-num">{tx("ยอดสุทธิจาก HIS (บาท)", "HIS net (THB)")}</th>
                  <th scope="col" className="hx-num">{tx("ลงบัญชี GL (บาท)", "Posted to GL (THB)")}</th>
                  <th scope="col" className="hx-num">{tx("ส่วนต่าง", "Variance")}</th>
                </tr>
              </thead>
              <tbody>
                {t.by_payer.map((p) => (
                  <tr key={p.payer_type}>
                    <th scope="row">{pick(PAYER_LABEL[p.payer_type])}</th>
                    <td className="hx-num tabular-nums">{fmtBaht(p.his_satang)}</td>
                    <td className="hx-num tabular-nums">{fmtBaht(p.gl_satang)}</td>
                    <td className="hx-num tabular-nums">{fmtBaht(p.diff_satang)}</td>
                  </tr>
                ))}
              </tbody>
              <tfoot>
                <tr>
                  <th scope="row">{tx("รวมทั้งวัน", "Day total")}</th>
                  <td className="hx-num tabular-nums" data-testid="tieout-his">{fmtBaht(t.his_net_satang)}</td>
                  <td className="hx-num tabular-nums" data-testid="tieout-gl">{fmtBaht(t.erp_gl_satang)}</td>
                  <td className="hx-num tabular-nums">{fmtBaht(t.diff_satang)}</td>
                </tr>
              </tfoot>
            </table>
          </div>
        </section>

        {entities.length > 0 ? (
          <section className="hx-block" aria-labelledby="hx-entities-h">
            <h2 id="hx-entities-h" className="hx-h2">{tx("ผลกระทบยอดรายกิจการ", "Tie-out by entity")}</h2>
            <div className="hx-scroll">
              <table className="hx-statement" data-testid="tieout-entities">
                <thead>
                  <tr>
                    <th scope="col">{tx("กิจการ", "Entity")}</th>
                    <th scope="col" className="hx-num">{tx("รายได้ไม่รวม VAT", "Revenue ex-VAT")}</th>
                    <th scope="col" className="hx-num">{tx("HIS ล่าสุด", "Latest HIS")}</th>
                    <th scope="col" className="hx-num">{tx("ส่วนต่าง", "Variance")}</th>
                    <th scope="col" className="hx-num">{tx("ข้อความ", "Messages")}</th>
                    <th scope="col">{tx("สถานะ", "Status")}</th>
                  </tr>
                </thead>
                <tbody>
                  {entities.map((e) => {
                    const st = e.status ?? "LIVE";
                    const tone = e.tie_out.tied ? (st === "PRE_OPENING" ? "info" : "ok") : "crit";
                    return (
                      <tr key={e.id} {...entityRec.rowProps(e)}>
                        <th scope="row">
                          {entityName(e, th)}
                          {e.beds ? <span className="hx-sub">{tx(`${e.beds} เตียง`, `${e.beds} beds`)}</span> : null}
                        </th>
                        <td className="hx-num tabular-nums">{fmtBaht(e.revenue_satang)}</td>
                        <td className="hx-num tabular-nums">{fmtBaht(e.tie_out.his_net_satang)}</td>
                        <td className="hx-num tabular-nums">{fmtBaht(e.tie_out.diff_satang)}</td>
                        <td className="hx-num tabular-nums">{count(e.tie_out.messages_posted)}</td>
                        <td>
                          <Status tone={tone}>{pick(STATUS_LABEL[st])}</Status>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </section>
        ) : null}
      </div>

      <div className="hx-stack">
        <section className="hx-block" aria-labelledby="hx-sim-h">
          <h2 id="hx-sim-h" className="hx-h2" ref={heading} tabIndex={-1}>{tx("ข้อความค่ารักษาจาก HIS", "HIS charge message")}</h2>
          <p className="hx-note">
            {samples.length ? tx(
              "เลือกตัวอย่างหรือแก้ไขข้อความ ตรวจสอบโรงพยาบาลในข้อความก่อนส่งทุกครั้ง",
              "Choose a sample or edit the message. Check the hospital in the message before each submission.",
            ) : tx("ตรวจสอบรหัสโรงพยาบาลและข้อความ DFT^P03 ก่อนส่ง", "Review the hospital code and DFT^P03 message before sending.")}
            <span role="status" data-testid="hl7-notice">
              {notice && <br />}
              {notice === "cleared" && tx("ล้างการแก้ไขข้อความแล้ว", "Message edits were cleared.")}
              {notice === "expired" && tx(
                "ไม่ได้ส่งข้อความครั้งนี้ กรุณาตรวจทานอีกครั้งก่อนส่ง",
                "Message not sent this time. Review it again before sending.",
              )}
            </span>
          </p>
          {samples.length > 0 && <label className="hx-row">
            <span className="hx-note">{tx("ข้อความตัวอย่าง", "Sample message")}</span>
            <select
              className="cl-input"
              data-testid="hl7-sample"
              value={sampleId}
              onChange={(e) => {
                const next = samples.find((s) => s.id === e.target.value) ?? samples[0];
                chosen.current = next.id;
                setSampleId(next.id);
                replace(sampleNow(next.id), "sample");
              }}
            >
              {samples.map((s) => (
                <option key={s.id} value={s.id}>
                  {pick(s.label)}
                </option>
              ))}
            </select>
          </label>}
          <details ref={editor} open={!samples.length}>
            <summary>{tx("ดูหรือแก้ข้อความต้นฉบับ", "View or edit the raw message")}</summary>
            <textarea
              className="hx-hl7"
              aria-label={tx("ข้อความต้นฉบับจาก HIS", "Raw message from the HIS")}
              spellCheck={false}
              ref={box}
              defaultValue={samples[0]?.hl7 ?? ""}
              onChange={(e) => replace(e.target.value, "edit")}
              data-testid="hl7-message"
            />
          </details>
          {onIngest ? <div className="hx-row">
            <button type="button" className="cl-btn cl-btn-primary" disabled={!source || isPending || blank || !!review} onClick={() => startReview(false)} data-testid="hl7-send">
              {tx("ตรวจทานก่อนส่ง", "Review before posting")}
            </button>
            <button type="button" className="cl-btn" disabled={!source || isPending || !sentOnce || !!review} onClick={() => startReview(true)} data-testid="hl7-replay">
              {tx("ตรวจทานก่อนส่งซ้ำ", "Review before resending")}
            </button>
          </div> : null}
          {onIngest && source && !isPending && review ? (
            <section className="hx-review" tabIndex={-1} aria-labelledby="hx-his-review-h" data-testid="hl7-review"
              ref={(node) => {
                // Capture focus before removal, even when access changes. Only a still-mounted panel restores it.
                if (!node) returnFocus.current = !!reviewRef.current?.contains(document.activeElement);
                reviewRef.current = node;
              }}>
              <h3 id="hx-his-review-h" className="hx-h2">
                {review.replay ? tx("ตรวจทานข้อความเดิมก่อนส่งซ้ำ", "Resend the same message") : tx("ตรวจทานข้อความก่อนส่ง", "Review this message")}
              </h3>
              <dl>
                <dt>{tx("ปลายทาง", "Destination")}</dt>
                <dd>{source === "live" ? tx("เซิร์ฟเวอร์ ERP", "ERP server") : tx("ระบบสาธิตในเบราว์เซอร์", "Local browser demo")}</dd>
                <dt>{tx("มุมมองกิจการ", "Business view")}</dt>
                <dd>{entityName(entity, th)}</dd>
              </dl>
              <p className="hx-note">
                {source === "live"
                  ? tx("เมื่อยืนยัน เซิร์ฟเวอร์อาจลงบัญชี ปฏิเสธ หรือแจ้งว่าข้อความซ้ำ", "After confirmation, the server may post to the ledger, reject the message or flag a duplicate.")
                  : tx("เมื่อยืนยัน ระบบจะประมวลผลในเบราว์เซอร์เท่านั้น ยอดสาธิตอาจเปลี่ยนแปลง", "Confirmation runs the message in this browser only. Demo totals may change.")}
              </p>
              <div className="hx-row">
                <button type="button" className="cl-btn hx-tap" data-testid="hl7-cancel" onClick={() => {
                  if (review !== draft.current.review) return;
                  cancelReview();
                  if (editor.current) editor.current.open = true;
                  box.current?.focus();
                }}>{tx("กลับไปแก้ไข", "Back to edit")}</button>
                <button type="button" className="cl-btn cl-btn-primary hx-tap" data-testid="hl7-confirm" disabled={isPending} onClick={confirm}>
                  {review.replay ? tx("ยืนยันส่งซ้ำ", "Confirm resend") : tx("ยืนยันส่ง", "Confirm submission")}
                </button>
              </div>
            </section>
          ) : null}
          {error ? (
            <p className="hx-error" role="alert">
              {error}
            </p>
          ) : null}
          <ol className="hx-log" aria-live="polite" data-testid="hl7-log">
            {log.map(({ seq, source: answeredBy, data }) => {
              const dup = data.status === "duplicate_ignored";
              const tone = dup ? "warn" : "ok";
              const reference = data.journal?.entry_ref?.trim() || data.entry_ref?.trim();
              const journalLabel = tx("สมุดรายวัน", "Journal");
              return (
                <li key={seq} className={`is-${tone}`} data-status={data.status}>
                  <div className="hx-row" style={{ justifyContent: "space-between" }}>
                    <Status tone={tone}>
                      {dup
                        ? tx("ข้อความซ้ำ ไม่ลงบัญชี", "Duplicate, nothing posted")
                        : tx(`ลงบัญชีแล้ว ${fmtBaht(data.posted_satang)}`, `Posted ${fmtBaht(data.posted_satang)}`)}
                    </Status>
                    <span className="tabular-nums">{data.msg_control_id}</span>
                  </div>
                  {dup ? (
                    <span>
                      {tx(
                        `เคยรับข้อความเลขที่ ${data.msg_control_id} แล้ว ยอด HIS และ GL จึงไม่เปลี่ยน`,
                        `Message ${data.msg_control_id} was already received, so HIS and GL totals are unchanged.`,
                      )}
                    </span>
                  ) : null}
                  {data.journal && data.journal.lines.length > 0 ? (
                    <details className="hx-his-journal">
                      <summary id={`hx-journal-${seq}`}>
                        {reference ? `${journalLabel} ${reference} · ${tx("ดูรายการ", "View lines")}` : tx("ดูรายการสมุดรายวัน", "View journal lines")}
                      </summary>
                      <div className="hx-scroll" role="region" aria-labelledby={`hx-journal-${seq}`} tabIndex={0}>
                        <table className="hx-statement is-compare">
                          <thead>
                            <tr>
                              <th scope="col">{tx("รหัสบัญชี", "Account code")}</th>
                              <th scope="col">{tx("ชื่อบัญชี", "Account name")}</th>
                              <th scope="col" className="hx-num">{tx("เดบิต (บาท)", "Debit (THB)")}</th>
                              <th scope="col" className="hx-num">{tx("เครดิต (บาท)", "Credit (THB)")}</th>
                            </tr>
                          </thead>
                          <tbody>
                            {data.journal.lines.map((line, i) => (
                              <tr key={`${line.account}-${line.payer_type ?? ""}-${line.cost_center ?? ""}-${i}`}>
                                <th scope="row" className="tabular-nums">{line.account}</th>
                                <td>
                                  {line.account_name}
                                  {line.cost_center ? <span className="hx-sub tabular-nums">{line.cost_center}</span> : null}
                                </td>
                                <td className="hx-num tabular-nums">{line.debit_satang > 0 ? fmtBaht(line.debit_satang) : ""}</td>
                                <td className="hx-num tabular-nums">{line.credit_satang > 0 ? fmtBaht(line.credit_satang) : ""}</td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </div>
                    </details>
                  ) : reference ? <span className="hx-his-journal">{journalLabel} {reference}</span> : null}
                  <span className="hx-sub">
                    {tx(
                      "ระบบอ่านเฉพาะเลขอ้างอิงและยอดเงิน ไม่เก็บข้อมูลผู้ป่วย ",
                      "Reads billing references and amounts only; patient fields are dropped. ",
                    )}
                    {answeredBy === "live" ? tx("ตอบโดยเซิร์ฟเวอร์", "Answered by the server.") : tx("ตอบโดยเอนจินสาธิต", "Answered by the demo engine.")}
                  </span>
                </li>
              );
            })}
          </ol>
        </section>

        <section className="hx-block" aria-labelledby="hx-wip-h">
          <h2 id="hx-wip-h" className="hx-h2">{tx("ผู้ป่วยในที่ยังไม่วางบิล", "Unbilled inpatient work in progress")}</h2>
          {wip ? (
            <>
              <dl className="hx-figures">
                <div>
                  <dt>{tx(`ยอดตั้งค้างรับ ณ สิ้นงวด ${fmtDate(wip.period, th)}`, `Accrual at period end ${fmtDate(wip.period, th)}`)}</dt>
                  <dd ref={fitFigure} className="tabular-nums" data-testid="ipd-wip">
                    {fmtBaht(wip.total_satang)}
                    <small>{tx(`${count(wip.encounters)} การรับบริการที่ยังไม่จำหน่าย`, `${count(wip.encounters)} open encounters`)}</small>
                  </dd>
                </div>
              </dl>
              <div className="hx-scroll">
                <table className="hx-statement">
                  <thead>
                    <tr>
                      <th scope="col">{tx("วันที่", "Date")}</th>
                      <th scope="col">{tx("บัญชี", "Account")}</th>
                      <th scope="col" className="hx-num">{tx("เดบิต", "Debit")}</th>
                      <th scope="col" className="hx-num">{tx("เครดิต", "Credit")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {[wip.accrual_date, wip.reversal_date].flatMap((date, entry) =>
                      [0, 1].map((side) => {
                        const receivable = side === entry;
                        return (
                          <tr key={`${date}-${side}`}>
                            <td>
                              {side === 0 ? fmtDate(date, th) : ""}
                              {side === 0 && entry === 1 ? <span className="hx-sub">{tx("กลับรายการอัตโนมัติ", "Automatic reversal")}</span> : null}
                            </td>
                            <td>
                              {receivable
                                ? tx("114000 รายได้ค้างรับผู้ป่วยในยังไม่วางบิล", "114000 Accrued income - IPD unbilled WIP")
                                : tx("410000 รายได้ค่ารักษาพยาบาล (ยกเว้น VAT)", "410000 Revenue - Medical service (VAT exempt)")}
                            </td>
                            <td className="hx-num tabular-nums">{side === 0 ? fmtBaht(wip.total_satang) : ""}</td>
                            <td className="hx-num tabular-nums">{side === 1 ? fmtBaht(wip.total_satang) : ""}</td>
                          </tr>
                        );
                      }),
                    )}
                  </tbody>
                </table>
              </div>
            </>
          ) : (
            <p className="hx-note">{tx("ไม่มีผู้ป่วยในค้างวางบิลในกิจการนี้", "No unbilled inpatient WIP for this entity.")}</p>
          )}
        </section>
      </div>
    </div>
  );
}
