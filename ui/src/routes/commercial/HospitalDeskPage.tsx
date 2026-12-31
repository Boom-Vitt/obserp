import { useQuery } from "@tanstack/react-query";
import { Link, useSearch } from "@tanstack/react-router";
import { useMemo, useState } from "react";
import { useAccess, useAuthSession } from "../../components/AuthGate";
import { fetchJSON, HttpError } from "../../lib/api";
import { useI18n, type Locale } from "../../lib/i18n";

interface QueueEntry {
  queue_ref: string;
  scheduled_at: string;
  destination: string;
  status: string;
}

const statuses: Record<string, { th: string; en: string }> = {
  booked: { th: "จองแล้ว", en: "Booked" },
  cancelled: { th: "ยกเลิก", en: "Cancelled" },
  completed: { th: "เสร็จสิ้น", en: "Completed" },
  no_show: { th: "ไม่มาตามนัด", en: "No show" },
};

// number is the entry's place in the current list (time order). One opened entry has none, and the stored reference
// only travels in the link, never on screen.
export function DeskEntry({ entry, locale, number }: { entry: QueueEntry; locale: Locale; number?: number }) {
  const th = locale === "th";
  const time = new Date(entry.scheduled_at);
  return <dl className="cl-card grid gap-3 sm:grid-cols-2 lg:grid-cols-4" data-testid="desk-entry">
    {number !== undefined && <div><dt className="cl-page-sub">{th ? "คิวที่" : "Queue no."}</dt>
      <dd><Link to="/clinic" search={{ queue_ref: entry.queue_ref }} className="cl-btn">
        {number} {th ? "เปิดคิว" : "Open entry"}
      </Link></dd></div>}
    <div><dt className="cl-page-sub">{th ? "เวลานัด (กรุงเทพฯ)" : "Scheduled time (Bangkok)"}</dt>
      <dd>{Number.isFinite(time.getTime()) ? <time dateTime={entry.scheduled_at}>
        {time.toLocaleString(th ? "th-TH" : "en-GB", { timeZone: "Asia/Bangkok", dateStyle: "medium", timeStyle: "short" })}
      </time> : "—"}</dd></div>
    <div><dt className="cl-page-sub">{th ? "จุดบริการ" : "Destination"}</dt><dd>{entry.destination}</dd></div>
    <div><dt className="cl-page-sub">{th ? "สถานะ" : "Status"}</dt><dd>{statuses[entry.status]?.[locale] ?? entry.status}</dd></div>
  </dl>;
}

export function HospitalDeskPage() {
  const { session, ready } = useAuthSession();
  const { desk, full } = useAccess();
  const { locale, routeTitle, t } = useI18n();
  const th = locale === "th";
  const { queue_ref } = useSearch({ strict: false }) as { queue_ref?: unknown };
  const reference = typeof queue_ref === "string" && queue_ref ? queue_ref : null;
  // Returning to the list starts a new view, even if both reads share a timestamp.
  const queryKey = useMemo(() => ["hospital-desk", session?.org_id, session?.user_id, session?.session_id, reference],
    [session?.org_id, session?.user_id, session?.session_id, reference]);
  const [manualRead, setManualRead] = useState<{ key: typeof queryKey; at: number }>();
  const endpoint = "/api/v2/commercial/clinic";
  const queue = useQuery({
    queryKey,
    queryFn: async ({ signal }) => reference
      ? [(await fetchJSON<{ item: QueueEntry }>(`${endpoint}/queue/${encodeURIComponent(reference)}`, { signal })).item]
      : (await fetchJSON<{ items: QueueEntry[] }>(endpoint, { signal })).items,
    enabled: ready && desk,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: true,
    refetchInterval: 30_000,
  });
  const status = queue.error instanceof HttpError ? queue.error.status : null;
  async function refresh() {
    setManualRead(undefined);
    const result = await queue.refetch();
    if (result.isSuccess && result.fetchStatus === "idle") {
      setManualRead({ key: queryKey, at: result.dataUpdatedAt });
    }
  }
  const description = reference
    ? (th ? "รายละเอียดคิว · ดูได้อย่างเดียว" : "Queue entry · Read-only")
    : full
      ? (th ? "ดูได้อย่างเดียว · คิววันนี้ตามเวลากรุงเทพฯ" : "Read-only · today’s queue in Bangkok time")
      : (th ? "ดูได้อย่างเดียว · คิวในกะปัจจุบันที่สาขาที่ได้รับมอบหมาย" : "Read-only · current shift at the assigned site");
  const readAt = queue.dataUpdatedAt ? new Date(queue.dataUpdatedAt) : null;
  const refreshed = queue.isSuccess && manualRead?.key === queryKey && manualRead.at === queue.dataUpdatedAt;
  const progress = queue.fetchStatus === "paused" ? (th ? "หยุดโหลดคิวชั่วคราว รอการเชื่อมต่อ" : "Queue read paused. Waiting for a connection.")
    : queue.isFetching && !readAt ? (th ? "กำลังโหลดคิว…" : "Loading queue…")
    : queue.isFetching ? (th ? "กำลังรีเฟรช…" : "Refreshing…")
    : refreshed ? (th ? "รีเฟรชสำเร็จ" : "Refresh complete") : null;
  return <section aria-labelledby="desk-heading" className="space-y-3">
    <header className="cl-page-head"><h1 id="desk-heading" className="cl-page-title" data-testid="page-title">{routeTitle("clinic")}</h1>
      <button className="cl-btn" disabled={!ready || !desk || queue.fetchStatus !== "idle"} onClick={() => void refresh()}>{t("refresh")}</button></header>
    {reference && <Link to="/clinic" className="cl-btn">{th ? "กลับไปยังคิว" : "Back to queue"}</Link>}
    {ready && desk && <>
      <p className="cl-page-sub">{description}</p>
      <p role="status" aria-atomic="true" className="cl-page-sub">
        {progress}
        {readAt && <> {th ? "อ่านสำเร็จล่าสุดบนอุปกรณ์นี้ (กรุงเทพฯ)" : "Last successful read on this device (Bangkok)"}{" "}
          <time dateTime={readAt.toISOString()}>{readAt.toLocaleString(th ? "th-TH" : "en-GB", {
            timeZone: "Asia/Bangkok", dateStyle: "medium", timeStyle: "medium",
          })}</time></>}
      </p>
    </>}
    {!ready ? <p role="status">{t("loadingWorkspace")}</p> : !desk ? <p className="cl-card" role="alert">
      {th ? "ไม่มีสิทธิ์เปิดคิวประชาสัมพันธ์ เฉพาะเจ้าหน้าที่เคาน์เตอร์หรือผู้ดูแลระบบ" : "No access: the desk queue is for desk staff and administrators."}
    </p> : queue.isError ? <p className="cl-card" role="alert">
      {status === 403 && full ? t("readRestricted")
        : status === 403 ? (th ? "คุณต้องได้รับมอบหมายให้เข้าเวรที่จุดบริการนี้จึงจะเปิดคิวได้" : "You need an active desk shift at your assigned site to open this queue.")
        : status === 404 ? (th ? "ไม่พบคิวที่เปิดดูได้" : "This queue entry is unavailable.")
        : (th ? "โหลดคิวไม่สำเร็จ กรุณารีเฟรชเพื่อลองอีกครั้ง" : "Failed to load the queue. Refresh to try again.")}
    </p> : queue.isPending ? null
      : queue.data.length === 0 ? <p className="cl-card">{th ? "ไม่มีรายการในคิว" : "No queue entries."}</p>
      : queue.data.map((entry, i) => <DeskEntry key={entry.queue_ref} entry={entry} locale={locale} number={reference ? undefined : i + 1} />)}
  </section>;
}
