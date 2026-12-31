import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useAuthSession } from "../../components/AuthGate";
import { fetchJSON, HttpError, readErrorKey } from "../../lib/api";
import { useI18n } from "../../lib/i18n";

export function CitedNote({ noteId }: { noteId: string }) {
  const { session, ready } = useAuthSession();
  const { t, locale, routeTitle } = useI18n();
  const note = useQuery({
    queryKey: ["cited-note", session?.org_id, session?.user_id, session?.session_id, session?.operating_site, noteId],
    queryFn: ({ signal }) => fetchJSON<{ item: { id: string; title: string; body: string } }>(
      `/api/v2/workspace/notes/${encodeURIComponent(noteId)}`, { signal }),
    enabled: ready,
    gcTime: 0,
    refetchOnWindowFocus: true,
  });
  const unavailable = note.error instanceof HttpError && [403, 404].includes(note.error.status);
  return <section className="cl-card space-y-3">
    <Link to="/notes" className="cl-btn">{routeTitle("notes")}</Link>
    {unavailable ? <p role="status">{locale === "th" ? "ไม่พบบันทึกที่เปิดอ่านได้" : "This note is unavailable."}</p>
      : note.isError ? <div role="alert" className="cl-row">
        <span>{t(readErrorKey(note.error))}</span>
        <button type="button" className="cl-btn" onClick={() => void note.refetch()}>{t("retry")}</button>
      </div>
      : note.isPending ? <p role="status">{t("loadingWorkspace")}</p>
      : <article className="space-y-2">
        <h1 className="cl-page-title break-words">{note.data.item.title}</h1>
        <p className="max-w-prose whitespace-pre-wrap break-words">{note.data.item.body}</p>
      </article>}
  </section>;
}
