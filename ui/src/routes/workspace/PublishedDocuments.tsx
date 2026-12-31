import { useQuery } from "@tanstack/react-query";
import { Link, useSearch } from "@tanstack/react-router";
import { useState } from "react";
import { useAuthSession } from "../../components/AuthGate";
import { fetchJSON, HttpError, readErrorKey } from "../../lib/api";
import { useI18n } from "../../lib/i18n";

interface Publication {
  id: string;
  document_code: string;
  version: number;
  title: string;
  department: string;
  effective_at: string | null;
}

type NativeRow = Publication & { status?: unknown; approved_by?: unknown; approved?: unknown };
type NativeList = { items: NativeRow[] };

function publishedRows({ items }: NativeList) {
  // Native publications returns all scoped, signed, active metadata. It ignores id and pagination.
  return items.filter(item => item.status === undefined && item.approved_by === undefined && item.approved === undefined &&
    typeof item.document_code === "string" && item.document_code.trim() &&
    Number.isInteger(item.version) && item.version > 0 && item.id === `${item.document_code}:${item.version}`);
}

const endpoint = "/api/v2/erp/dms/publications";
const pageSize = 25;

export function PublishedDocuments({ available }: { available: boolean }) {
  const { session, ready } = useAuthSession();
  const { locale, t } = useI18n();
  const th = locale === "th";
  const { publication } = useSearch({ strict: false }) as { publication?: unknown };
  const selected = typeof publication === "string" && publication.length > 0 ? publication : null;
  const [offset, setOffset] = useState(0);
  const identity = ["dms-publications", session?.org_id, session?.user_id, session?.session_id];
  const list = useQuery({
    queryKey: [...identity, "list", offset],
    queryFn: async ({ signal }) => {
      const data = await fetchJSON<{ documents: Publication[] } | NativeList>(
        `${endpoint}?limit=${pageSize + 1}&offset=${offset}`, { signal });
      return "documents" in data ? data.documents : publishedRows(data).slice(offset, offset + pageSize + 1);
    },
    enabled: ready && available && !selected,
    gcTime: 0,
    refetchOnWindowFocus: true,
  });
  const detail = useQuery({
    queryKey: [...identity, "detail", selected],
    queryFn: async ({ signal }) => {
      const data = await fetchJSON<{ document: (Publication & { body: string }) | null } | NativeList>(
        `${endpoint}?id=${encodeURIComponent(selected!)}`, { signal });
      if ("document" in data) return data.document?.id === selected ? data.document : null;
      const row = publishedRows(data).find(item => item.id === selected);
      return row ? { ...row, body: null } : null;
    },
    enabled: ready && available && !!selected,
    gcTime: 0,
    refetchOnWindowFocus: true,
  });
  if (!available && !selected) return null;

  const query = selected ? detail : list;
  const doc = detail.data;
  const entries = list.data ?? [];
  const unavailable = !available || !ready || (!!selected && detail.isSuccess && !doc) ||
    (query.error instanceof HttpError && [403, 404].includes(query.error.status));

  return <section className="cl-card space-y-3" aria-labelledby="publications-heading">
    <h2 className="text-base font-semibold" id="publications-heading">
      {th ? "ระเบียบปฏิบัติที่ประกาศใช้" : "Published procedures"}
    </h2>
    {selected && <Link to="/drive" className="cl-btn">{th ? "กลับไปยังรายการ" : "Back to documents"}</Link>}
    {unavailable ? <p role="status">{th ? "ไม่พบเอกสารที่เปิดอ่านได้" : "This document is unavailable."}</p>
      : query.isError ? <div role="alert" className="cl-row"><span>{t(readErrorKey(query.error))}</span>
        <button className="cl-btn" onClick={() => void query.refetch()}>{t("retry")}</button></div>
      : query.isPending ? <p role="status">{t("loadingWorkspace")}</p>
      : selected && doc ? <article className="space-y-2" data-testid="publication-detail">
        <h3 className="font-semibold">{doc.title}</h3>
        <p className="cl-page-sub">{doc.document_code} · v{doc.version} · {doc.department}</p>
        <p className="max-w-prose whitespace-pre-wrap break-words">{doc.body ??
          (th ? "ระบบนี้แสดงเฉพาะข้อมูลเอกสาร ยังไม่มีเนื้อหาให้เปิดอ่าน" : "Only metadata is available. No document content is provided.")}</p>
      </article> : <>
        {entries.length ? <ul className="space-y-3">
          {entries.slice(0, pageSize).map(item => <li key={item.id}>
            <Link className="underline break-words" to="/drive" search={{ publication: item.id }}>{item.title}</Link>
            <p className="cl-page-sub">{item.document_code} · v{item.version} · {item.department}</p>
          </li>)}
        </ul> : <p>{th ? "ไม่มีเอกสารในหน้านี้" : "No publications on this page."}</p>}
        {(offset > 0 || entries.length > pageSize) && <div className="cl-row">
          <button className="cl-btn" disabled={!offset} onClick={() => setOffset(offset - pageSize)}>{th ? "ก่อนหน้า" : "Previous"}</button>
          <button className="cl-btn" disabled={entries.length <= pageSize} onClick={() => setOffset(offset + pageSize)}>{th ? "ถัดไป" : "Next"}</button>
        </div>}
      </>}
  </section>;
}
