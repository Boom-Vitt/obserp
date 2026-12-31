/** Production requests fail closed. Fixture exercises provide their own transport. */
import {
  fetchHospitalOverview,
  postDfCalculate,
  postHisIngest,
  postVatApportion,
  HospitalAuthError,
  type DfRequest,
  type DfResult,
  type HospitalOverview,
  type ScopedHospitalOverview,
  type IngestResult,
  type VatRequest,
  type VatResult,
} from "../../lib/hospitalApi";
import { HttpError } from "../../lib/api";
import { useCallback, useLayoutEffect, useRef, useState } from "react";
import { apportionVat, calculateDf, cloneSimLedger, ingestHl7, type SimLedger, type BiomedAsset, VatInputOverflowError } from "./engine";
import type { Bilingual } from "./ui";
import type { SampleMessage } from "./fixtures";

export type Source = "live" | "demo";
interface Sourced<T> {
  data: T;
  source: Source;
}

/** A live hospital service that lacks this endpoint: a live view must not answer from the demo engine instead. */
export class HospitalUnavailableError extends Error {}

const missing = () => new HospitalUnavailableError("Hospital endpoint not available on this server");

/** live=false is the explicit demo view; in a live view a 404/405 rejects. */
async function sourced<T>(live: boolean, call: () => Promise<T | null>, demo: () => T): Promise<Sourced<T>> {
  if (!live) {
    if (import.meta.env.MODE !== "test") throw missing();
    return { data: demo(), source: "demo" };
  }
  const data = await call();
  if (data === null) throw missing();
  return { data, source: "live" };
}

/** What an executive should do about a failed hospital call, in plain words, without HTTP details. */
/** A form value the user must correct before anything is sent; carries its own advice. */
export class HospitalInputError extends Error {
  constructor(readonly advice: Bilingual) {
    super(advice.en);
  }
}

const REJECTED: Bilingual = { th: "ระบบไม่รับรายการนี้ กรุณาตรวจข้อมูลที่กรอกแล้วลองใหม่", en: "The server did not accept this entry. Check what you entered and try again." };

export function errorAdvice(err: unknown): Bilingual {
  if (err instanceof HospitalInputError) return err.advice;
  if (err instanceof VatInputOverflowError) {
    const activity = err.vatable && err.exempt
      ? { th: "ทั้งกิจการที่เสีย VAT และกิจการยกเว้น", en: "both taxable and exempt activities" }
      : err.vatable
        ? { th: "กิจการที่เสีย VAT", en: "taxable activity" }
        : { th: "กิจการยกเว้น", en: "exempt activity" };
    return {
      th: `ยอดภาษีซื้อรวมสูงเกินไป กรุณาลดภาษีซื้อโดยตรงของ${activity.th} หรือลดภาษีซื้อส่วนกลาง`,
      en: `The input VAT total is too high. Reduce direct input VAT for ${activity.en} or reduce common input VAT.`,
    };
  }
  if (err instanceof HttpError) {
    // Status decides the advice; the server's reason and code stay out of the screen.
    if (err.status === 401 || err.status === 403) return errorAdvice(new HospitalAuthError(err.message));
    if (err.status === 404 || err.status === 405) return errorAdvice(new HospitalUnavailableError(err.message));
    if (err.status === 400 || err.status === 409 || err.status === 422) return REJECTED;
  }
  if (err instanceof HospitalAuthError) return { th: "ระบบไม่อนุญาตให้ดูหรือบันทึกข้อมูลนี้ กรุณาติดต่อผู้ดูแลระบบเพื่อขอสิทธิ์", en: "You are not allowed to view or record this. Contact the administrator for access." };
  if (err instanceof HospitalUnavailableError) return { th: "ระบบนี้ยังไม่เปิดใช้งาน กรุณาติดต่อผู้ดูแลระบบ", en: "This service is not enabled on the server. Contact the administrator." };
  if (err instanceof TypeError || (err instanceof DOMException && (err.name === "TimeoutError" || err.name === "AbortError")))
    return { th: "เชื่อมต่อเซิร์ฟเวอร์ไม่ได้หรือใช้เวลานานเกินไป กรุณาลองใหม่อีกครั้ง", en: "Could not reach the server in time. Please try again." };
  return { th: "ระบบขัดข้อง กรุณาลองใหม่อีกครั้ง หากยังไม่สำเร็จให้ติดต่อผู้ดูแลระบบ", en: "Something went wrong. Please try again; if it keeps failing, contact the administrator." };
}

type LoadedOverview =
  | { source: "demo"; data: HospitalOverview; assets: BiomedAsset[]; messages: SampleMessage[] }
  | { source: "live"; data: ScopedHospitalOverview; messages?: SampleMessage[] }
  | { source: "inventory"; data: ScopedHospitalOverview };

export async function loadOverview(): Promise<LoadedOverview> {
  const live = await fetchHospitalOverview();
  if (!live) throw missing();
  const { sample_hl7: _, ...book } = live;
  if (book.demo === false) return { source: "live", data: book };
  // The inventory ledger can be real even when the finance book is seeded.
  const { as_of, persistence, scope, pharmacy } = book;
  if (pharmacy?.real_stock !== true) throw missing();
  return { source: "inventory", data: { as_of, persistence, scope, pharmacy, demo: true } };
}

/** `live` is the overview's source: once the API is known to be absent, POSTs stay in the demo engine. */
export async function ingestHis(
  live: boolean,
  hl7: string,
  ledger: SimLedger,
): Promise<Sourced<IngestResult> & { ledger: SimLedger }> {
  if (live) {
    const remote = await postHisIngest(hl7);
    if (remote === null) throw missing();
    return { data: remote, source: "live", ledger };
  }
  if (import.meta.env.MODE !== "test") throw missing();
  const next = cloneSimLedger(ledger);
  const data = ingestHl7(next, hl7);
  return { data, source: "demo", ledger: next };
}

export const runDf = (live: boolean, req: DfRequest): Promise<Sourced<DfResult>> => sourced(live, () => postDfCalculate(req), () => calculateDf(req));

export const runVat = (live: boolean, req: VatRequest): Promise<Sourced<VatResult>> => sourced(live, () => postVatApportion(req), () => apportionVat(req));

let stamps = 0;

/**
 * Every request carries the provenance it started under: the source it was asked of, the page
 * mount and how many times the source has changed since. `stamp` keys cached answers to all three;
 * `begin` returns a check that fails once the page has switched source (even back again, as in
 * live → demo → live), unmounted or remounted, or the request was cancelled, so a late answer is dropped.
 */
export function useRequestGuard(provenance: string) {
  const [held, setHeld] = useState(() => ({ provenance, id: ++stamps }));
  if (held.provenance !== provenance) setHeld({ provenance, id: ++stamps });
  const stamp = `${provenance}#${held.id}`;
  const now = useRef<string | null>(stamp);
  useLayoutEffect(() => {
    now.current = stamp;
    return () => {
      now.current = null;
    };
  }, [stamp]);
  const begin = useCallback((signal?: AbortSignal) => {
    const started = now.current;
    return () => started !== null && started === now.current && !signal?.aborted;
  }, []);
  return { stamp, begin };
}
