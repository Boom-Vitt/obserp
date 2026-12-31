import { AccessLink } from "../../components/AccessLink";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useState, type FormEvent } from "react";
import { useNavigate } from "@tanstack/react-router";

import { BookOpen, CheckCircle2, LockKeyhole, MessageSquare, RefreshCw, ScanLine, Sparkles, UserRound, Users } from "lucide-react";
import { Can, useAccess, useAuthSession } from "../../components/AuthGate";
import { MarkdownView } from "../../components/ai/MarkdownView";
import { useToast } from "../../components/ToastProvider";
import { fetchJSON, HttpError, readErrorKey, writeErrorKey, type ModuleListResponse } from "../../lib/api";
import { getActiveBotId } from "../../lib/aiBotsApi";
import { askKb, parseAiMention, type KbAskResponse } from "../../lib/kbAssistant";
import { useI18n } from "../../lib/i18n";
import { authorLabel, cellText, channelLabel, formatDateValue, valueLabel } from "../../lib/labels";
import { isNativeMobileShell } from "../../lib/platform";
import { useWorkspaceEditor } from "./WorkspaceEditor";
import { SharedDomainPage } from "../SharedDomainPage";

const LazyAiChat = lazy(() => import("../../components/ai/AiChat"));
const LazyObjectIdentify = lazy(() => import("../../components/ai/ObjectIdentifyPanel"));
const LazyOcrWorkbench = lazy(() => import("../../components/ai/OcrWorkbenchPanel"));
const LazyKnowledgePage = lazy(() => import("../../components/ai/KnowledgePage"));
const LazyPublishedDocuments = lazy(() => import("./PublishedDocuments").then((m) => ({ default: m.PublishedDocuments })));
import { LazyRemoteServerDeck } from "./lazyRemote";

interface LearnLesson {
  id: string;
  sort: number;
  kind: string;
  title_th: string;
  title_en: string;
  body_th?: string;
  body_en?: string;
  duration_s?: number;
  question_count?: number;
  status?: string;
}

interface LearnCourse {
  id: string;
  title: string;
  title_th?: string;
  title_en?: string;
  summary?: string;
  track: string;
  completion_pct?: number;
  lesson_count?: number;
  lessons?: LearnLesson[];
}

type ChatRoom = { id: string; name: string; kind: "public" | "private" | "group" | "dm"; joined: boolean; peer_id?: string };
type ChatDirectory = { user_id: string; channels: ChatRoom[]; people: { id: string; name: string }[] };
type ChatTarget = { user_id: string } | { channel_id: string };
type ChatReply = { room: string; question: string; reply?: KbAskResponse; error?: string };
const chatPath = "/api/v2/workspace/chat";

// Duplicate names get a stable, distinguishing suffix in both the picker and the conversation heading.
function chatLabels(items: { id: string; name: string }[]) {
  const names = new Map<string, string[]>();
  for (const { id, name } of items) {
    const ids = names.get(name) ?? [];
    ids.push(id);
    names.set(name, ids);
  }
  const labels = new Map<string, string>();
  for (const [name, ids] of names) {
    let width = 4;
    while (width < 36 && new Set(ids.map(id => id.slice(-width))).size < ids.length) width += 4;
    for (const id of ids) labels.set(id, ids.length > 1 ? name + " · " + id.slice(-width) : name);
  }
  return labels;
}

export function ChatPage() {
  const { ready, session } = useAuthSession();
  const { t } = useI18n();
  const access = useAccess();
  if (!ready) return null;
  if (!access.can("chat")) return <p role="alert" className="cl-page-sub">{t("readRestricted")}</p>;
  const scope = [session?.org_id, session?.user_id, session?.session_id, session?.operating_site];
  return <WorkspaceChat key={JSON.stringify(scope)} scope={scope} />;
}

function WorkspaceChat({ scope }: { scope: (string | null | undefined)[] }) {
  const { locale, routeTitle, t } = useI18n();
  const th = locale === "th";
  const { session } = useAuthSession();
  const access = useAccess();
  const canSend = access.can("chat", "create") && !session?.roles?.includes("internal_audit");
  const canAsk = access.can("assistant") && (session?.permissions?.includes("kb:ask") ?? true);
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const [selection, setSelection] = useState<ChatTarget>();
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [replies, setReplies] = useState<ChatReply[]>([]);
  const key = ["workspace", "chat", ...scope];
  const listKey = [...key, "channels"];
  const directory = useQuery({
    queryKey: listKey,
    queryFn: async ({ signal }) => {
      const data = await fetchJSON<ChatDirectory>(chatPath + "/channels", { signal });
      if (!data.user_id || (session?.user_id && data.user_id !== session.user_id) ||
          !Array.isArray(data.channels) || !Array.isArray(data.people)) throw new Error("Invalid chat directory");
      return data;
    },
    staleTime: 0, gcTime: 0, retry: false, networkMode: "always", refetchInterval: 30_000,
  });
  const list = directory.isSuccess ? directory.data : undefined;
  const teams = list?.channels.filter(c => c.kind !== "dm") ?? [];
  const dms = new Map(list?.channels.filter(c => c.kind === "dm" && c.joined).map(c => [c.peer_id, c]));
  const people = list?.people.filter(p => p.id !== list.user_id && (canSend || dms.has(p.id))) ?? [];
  const kinds = th
    ? { public: "ช่องสาธารณะ", private: "ช่องส่วนตัว", group: "กลุ่มทีม", dm: "แชทส่วนตัว" }
    : { public: "Public channel", private: "Private channel", group: "Team group", dm: "Direct message" };
  const teamNames = chatLabels(teams.map(c => ({ id: c.id, name: channelLabel(c.name || c.id, locale) })));
  const personNames = chatLabels(people.map(p => ({ id: p.id, name: authorLabel(p.name.includes("@") ? "" : p.name, locale) })));

  // Only default on the first load. Losing a selected room must never redirect a draft elsewhere.
  const first = teams.find(c => c.joined && c.kind === "public" && c.name === "general") ?? teams.find(c => c.joined);
  const target = selection ?? (first && { channel_id: first.id });
  useEffect(() => {
    if (!selection && first) setSelection({ channel_id: first.id });
  }, [selection, first]);
  const personId = target && "user_id" in target ? target.user_id : "";
  const channelId = target && "channel_id" in target ? target.channel_id : "";
  const title = personId ? personNames.get(personId) : teamNames.get(channelId);
  const room = personId ? dms.get(personId) : teams.find(c => c.id === channelId);
  const roomId = title && room?.joined ? room.id : "";
  const messageKey = [...key, roomId];
  const history = useQuery({
    queryKey: messageKey,
    queryFn: async ({ signal }) => {
      const result = await fetchJSON<ModuleListResponse>(chatPath + "?channel_id=" + encodeURIComponent(roomId), { signal });
      if ((session?.org_id && result.org_id !== session.org_id) || !Array.isArray(result.items) ||
          result.items.some(row => row.channel_id !== roomId)) throw new Error("Unexpected chat history");
      return result;
    },
    enabled: Boolean(roomId), staleTime: 0, gcTime: 0, retry: false, networkMode: "always", refetchInterval: 8_000,
  });

  const open = useMutation({
    mutationFn: async (requested: ChatTarget) => {
      const result = await fetchJSON<{ channel_id: string }>(chatPath + "/open", { method: "POST", body: JSON.stringify(requested) });
      // Only a fresh directory can bind a new DM to its peer. A late open never takes over the current selection.
      const fresh = await directory.refetch({ throwOnError: true });
      const match = fresh.data?.channels.find(c => c.id === result.channel_id && c.joined);
      if (!match || ("user_id" in requested ? match.kind !== "dm" || match.peer_id !== requested.user_id
        : match.kind !== "public" || match.id !== requested.channel_id)) throw new Error("Missing chat membership");
    },
    retry: false, networkMode: "always",
  });

  const send = useMutation({
    mutationFn: async (post: { channel_id: string; body: string }) => {
      const result = await fetchJSON<{ item: { channel_id: string; author_id: string } }>(chatPath, { method: "POST", body: JSON.stringify(post) });
      if (result.item?.channel_id !== post.channel_id || result.item.author_id !== list?.user_id) throw new Error("Unexpected chat receipt");
    },
    retry: false, networkMode: "always",
  });
  const body = drafts[roomId] ?? "";
  const failed = send.isError && send.variables.channel_id === roomId;
  const denied = failed && send.error instanceof HttpError && [401, 403, 404, 409].includes(send.error.status);
  const readable = Boolean(roomId && history.isSuccess && !denied);
  const aiReplies = readable ? replies.filter(r => r.room === roomId) : [];
  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (!canSend || !readable || !body.trim() || send.isPending) return;
    send.mutate({ channel_id: roomId, body }, {
      onSuccess: () => {
        setDrafts(prev => prev[roomId] === body ? { ...prev, [roomId]: "" } : prev);
        void queryClient.invalidateQueries({ queryKey: messageKey, exact: true });
        void queryClient.invalidateQueries({ queryKey: ["workspace", "summary"] });
        pushToast((th ? "ส่งข้อความถึง " : "Sent to ") + title, "success");
        const question = canAsk && parseAiMention(body);
        if (!question) return;
        // Only the person who asked sees the answer, in the room where they asked.
        const entry = { room: roomId, question };
        setReplies(prev => [...prev, entry]);
        const finish = (result: ChatReply) => setReplies(prev => prev.map(r => r === entry ? result : r));
        askKb(question, null, undefined, getActiveBotId()).then(
          reply => finish({ ...entry, reply }),
          err => finish({ ...entry, error: t(readErrorKey(err)) }),
        );
      },
    });
  };

  const refresh = async () => {
    const current = await directory.refetch();
    if (current.isSuccess && roomId && current.data.channels.some(c => c.id === roomId && c.joined)) {
      const updated = await history.refetch();
      if (denied && updated.isSuccess) send.reset();
    }
  };

  return (
    <section aria-labelledby="title-chat" className="min-w-0 space-y-3">
      <div className="cl-page-head">
        <h1 id="title-chat" className="cl-page-title" data-testid="page-title">{routeTitle("chat")}</h1>
        <button type="button" className="cl-btn" data-testid="chat-refresh" onClick={() => void refresh()} disabled={directory.isFetching}>
          <RefreshCw size={15} aria-hidden />{t("refresh")}
        </button>
      </div>

      {directory.isError ? <p role="alert" className="cl-page-sub">{t(readErrorKey(directory.error))}</p>
        : !list ? <p role="status" className="cl-page-sub">{th ? "กำลังโหลดรายชื่อและช่องทีม…" : "Loading people and channels…"}</p>
        : <>
          <div className="cl-card grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="grid min-w-0 gap-1 text-sm font-semibold">
              <span className="flex items-center gap-2"><Users size={16} aria-hidden />{th ? "ช่องแผนกและทีม" : "Department and team channels"}</span>
              <select name="channel" data-testid="chat-channel" className="cl-input w-full text-base" style={{ minWidth: 0 }}
                disabled={!teams.length} value={teamNames.has(channelId) ? channelId : ""} onChange={e => setSelection({ channel_id: e.target.value })}>
                <option value="" disabled>{th ? "เลือกช่องทีม" : "Choose a channel"}</option>
                {(["public", "private", "group"] as const).map(kind => {
                  const group = teams.filter(c => c.kind === kind);
                  return group.length > 0 && <optgroup key={kind} label={kinds[kind]}>
                    {group.map(c => <option key={c.id} value={c.id}>
                      {teamNames.get(c.id)}{!c.joined && (th ? " (ยังไม่ได้เข้าร่วม)" : " (not joined)")}
                    </option>)}
                  </optgroup>;
                })}
              </select>
            </label>
            <label className="grid min-w-0 gap-1 text-sm font-semibold">
              <span className="flex items-center gap-2"><UserRound size={16} aria-hidden />{th ? "คุยรายบุคคล" : "Direct messages"}</span>
              <select name="person" data-testid="chat-person" className="cl-input w-full text-base" style={{ minWidth: 0 }}
                disabled={!people.length} value={personNames.has(personId) ? personId : ""} onChange={e => setSelection({ user_id: e.target.value })}>
                <option value="" disabled>{th ? "เลือกผู้ร่วมงาน" : "Choose a colleague"}</option>
                {people.map(p => <option key={p.id} value={p.id}>{personNames.get(p.id)}</option>)}
              </select>
            </label>
          </div>

          {!title ? <p role="status" className="cl-page-sub">
            {target ? (th ? "ไม่พบห้องหรือผู้ร่วมงานนี้แล้ว กรุณาเลือกใหม่" : "This room or person is no longer available. Please choose another.")
              : teams.length || people.length ? (th ? "เลือกช่องทีม หรือเลือกผู้ร่วมงานเพื่อคุยส่วนตัว" : "Choose a team channel or a colleague to begin.")
                : (th ? "ยังไม่มีช่องทีมหรือผู้ร่วมงานให้เลือก" : "No channels or colleagues are available yet.")}
          </p> : <div className="cl-card min-w-0 space-y-3">
            <header className="flex flex-wrap items-center justify-between gap-2" aria-live="polite">
              <h2 className="min-w-0 text-lg font-bold [overflow-wrap:anywhere]" data-testid="chat-recipient">
                {!personId && <span aria-hidden className="mr-1 text-[var(--muted-ink)]">#</span>}{title}
              </h2>
              <span className="flex items-center gap-1 text-sm text-[var(--muted-ink)]">
                {room?.kind !== "public" && <LockKeyhole size={14} aria-hidden />}{kinds[room?.kind ?? "dm"]}
              </span>
            </header>

            {!roomId ? <>
              {canSend ? <button type="button" className="cl-btn cl-btn-primary" data-testid="chat-open"
                disabled={open.isPending} onClick={() => target && open.mutate(target)}>
                {open.isPending ? (th ? "กำลังเปิด…" : "Opening…")
                  : personId ? (th ? "เปิดแชทส่วนตัว" : "Open direct message") : (th ? "เข้าร่วมช่อง" : "Join channel")}
              </button> : <p className="cl-page-sub">{t("readRestricted")}</p>}
              {open.isError && open.variables === target && <p role="alert">
                {th ? "เปิดแชทไม่ได้ รีเฟรชรายชื่อแล้วลองอีกครั้ง" : "Could not open this chat. Refresh the list and try again."}
              </p>}
            </> : !readable ? (
              denied || history.isError ? <p role="alert">{t(readErrorKey(denied ? send.error : history.error))}</p>
                : <p role="status">{th ? "กำลังโหลดข้อความ…" : "Loading messages…"}</p>
            ) : <>
              {canSend && <form className="cl-row" onSubmit={onSubmit}>
                <input name="body" data-testid="chat-body" className="cl-input text-base"
                  style={{ minWidth: 0, flex: "1 1 16rem" }} maxLength={4000} autoComplete="off"
                  aria-label={(th ? "ส่งข้อความถึง " : "Message ") + title}
                  placeholder={canAsk ? t("chatBodyPlaceholder") : th ? "พิมพ์ข้อความ" : "Type a message"}
                  disabled={send.isPending && send.variables.channel_id === roomId}
                  value={body} onChange={e => {
                    const text = e.target.value;
                    setDrafts(prev => ({ ...prev, [roomId]: text }));
                  }} />
                <button type="submit" className="cl-btn cl-btn-primary" data-testid="chat-send" disabled={send.isPending || !body.trim()}>
                  <MessageSquare size={15} aria-hidden />{t("sendChat")}
                </button>
                {failed && <div className="flex w-full flex-wrap items-center justify-between gap-2" role="alert" data-testid="chat-send-error">
                  <span>{th ? "ส่งข้อความไม่สำเร็จ ข้อความยังอยู่ในช่องพิมพ์" : "Could not send. Your message is still in the editor."}</span>
                  <button type="submit" className="cl-btn min-h-11" data-testid="chat-send-retry" disabled={!body.trim()}>{t("retry")}</button>
                </div>}
              </form>}
              {aiReplies.length > 0 ? (
                <div className="min-w-0 space-y-2 [overflow-wrap:anywhere]" data-testid="chat-ai-replies">
                  {aiReplies.map((r, idx) => (
                    <div key={idx} className="cl-chat-ai-reply">
                      <div className="text-xs font-bold text-[var(--muted-ink)]"><Sparkles size={14} className="inline" aria-hidden /> obserp AI · {th ? "เห็นเฉพาะคุณ" : "Only you"} · {r.question}</div>
                      <div className="mt-1 text-sm">
                        <MarkdownView content={r.error ?? r.reply?.answer ?? (th ? "กำลังค้นหาในคลังความรู้…" : "Searching the knowledge base…")} />
                      </div>
                      {r.reply?.citations?.length ? (
                        <div className="cl-citation-list">
                          {r.reply.citations.map((c, i) => (
                            <AccessLink key={`${c.article_id}-${i}`} to="/ai" search={{ article: c.article_id } as never} className="cl-citation-chip">
                              <BookOpen size={11} aria-hidden />
                              <span>
                                [{i + 1}] {c.title || c.article_id}
                              </span>
                            </AccessLink>
                          ))}
                        </div>
                      ) : null}
                    </div>
                  ))}
                </div>
              ) : null}
              <div data-testid="chat-history" role="region" className="grid min-w-0 gap-3 border-t border-[var(--border)] pt-3" aria-live="polite" aria-label={title}>
                {history.data && history.data.items.length > 0 && <span className="text-xs tabular-nums text-[var(--muted-ink)]">
                  {history.data.has_more && (th ? "ล่าสุด " : "Latest ")}{history.data.items.length} {th ? "ข้อความ" : history.data.items.length === 1 ? "message" : "messages"}
                </span>}
                {history.data?.items.length === 0 && <p className="cl-page-sub">
                  {th ? "ยังไม่มีข้อความในห้องนี้" : "No messages in this conversation yet."}
                </p>}
                {history.data?.items.map(row => {
                  const own = row.author_id === list.user_id;
                  const name = String(row.author_name ?? "");
                  return <article key={String(row.id)}
                    className={"min-w-0 max-w-[92%] rounded-2xl px-3 py-2 [overflow-wrap:anywhere] sm:max-w-[80%] " +
                      (own ? "justify-self-end rounded-tr-sm bg-[var(--accent-bg)]" : "justify-self-start rounded-tl-sm bg-[var(--stage)]")}>
                    <div className="flex flex-wrap items-baseline gap-x-3 text-xs">
                      <strong>{own ? (th ? "คุณ" : "You") : authorLabel(name.includes("@") ? "" : name, locale)}</strong>
                      <time className="tabular-nums" dateTime={String(row.created_at ?? "")}>{formatDateValue(String(row.created_at ?? ""), locale)}</time>
                    </div>
                    <p className="mt-1 whitespace-pre-wrap text-base">{String(row.body ?? "")}</p>
                  </article>;
                })}
              </div>
            </>}
          </div>}
        </>}
    </section>
  );
}

export function NotesPage() {
  const navigate = useNavigate();
  return (
    <SharedDomainPage
      routeKey="notes"
      endpoint="/api/v2/workspace/notes"
      onOpen={(row) => void navigate({ to: "/notes/$noteId", params: { noteId: String(row.id) } })}
      columns={[
        { key: "title", label: "Title" },
        { key: "tags", label: "Tags" },
        { key: "updated_at", label: "Updated" },
      ]}
    >
      <NoteForm />
    </SharedDomainPage>
  );
}

export function NoteForm({ initialTitle = "" }: { initialTitle?: string }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const [title, setTitle] = useState(initialTitle);
  const [tags, setTags] = useState("");

  const createNote = useMutation({
    mutationFn: () =>
      fetchJSON<{ item: Record<string, unknown> }>("/api/v2/workspace/notes", {
        method: "POST",
        body: JSON.stringify({ title, tags }),
      }),
    onSuccess: () => {
      setTitle("");
      setTags("");
      pushToast(t("savedSuccess"), "success");
      void queryClient.invalidateQueries({ queryKey: ["module", "/api/v2/workspace/notes"] });
      void queryClient.invalidateQueries({ queryKey: ["workspace", "summary"] });
    },
  });

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (createNote.isPending || !title.trim()) return;
    createNote.mutate();
  };

  return (
    <Can module="notes" action="create"><form className="cl-card cl-row" style={{ marginTop: 12 }} onSubmit={handleSubmit}>
      <input
        name="title"
        className="cl-input"
        placeholder={t("noteTitlePlaceholder")}
        value={title}
        onChange={(e) => setTitle(e.target.value)}
      />
      <input
        name="tags"
        className="cl-input"
        placeholder={t("noteTagsPlaceholder")}
        value={tags}
        onChange={(e) => setTags(e.target.value)}
      />
      <button type="submit" className="cl-btn cl-btn-primary" disabled={createNote.isPending}>
        {t("addNote")}
      </button>
      {createNote.isError ? (
        <span className="cl-page-sub" role="alert">
          {t(writeErrorKey(createNote.error))}
        </span>
      ) : null}
    </form></Can>
  );
}

export function DrivePage() {
  const editor = useWorkspaceEditor("drive");
  const { session } = useAuthSession();
  const { routeTitle, locale } = useI18n();
  const access = useAccess();
  const publications = session?.has_published_documents === true && (
    <Suspense fallback={null}>
      <LazyPublishedDocuments available />
    </Suspense>
  );
  if (access.can("drive")) {
    return <SharedDomainPage
      routeKey="drive"
      endpoint="/api/v2/workspace/drive"
      columns={[
        { key: "name", label: "File", render: (row) => {
          const id = typeof row.id === "string" ? row.id.trim() : "";
          const rawName = typeof row.name === "string" ? row.name : "";
          const name = cellText("name", row.name, locale);
          return id
            ? <><a className="underline underline-offset-2" href={`/api/v2/workspace/drive/${encodeURIComponent(id)}`} download={rawName || undefined}>{name}</a>{editor.details(row)}</>
            : name;
        } },
        { key: "mime_type", label: "Type" },
        { key: "size_bytes", label: "Size (bytes)" },
        { key: "updated_at", label: "Updated" },
      ]}
    >
      {editor.controls}
      {publications}
      <h2 className="mt-4 text-base font-semibold">{locale === "th" ? "ไฟล์ในไดรฟ์" : "Drive files"}</h2>
    </SharedDomainPage>;
  }
  return (
    <section className="space-y-4" aria-labelledby="documents-heading">
      <h1 className="cl-page-title" id="documents-heading" data-testid="page-title">{routeTitle("drive")}</h1>
      {publications}
    </section>
  );
}

// PostgreSQL projects status into room. Memory fixtures supply literal room names instead.
const meetingStatuses = new Set(["scheduled", "live", "ended", "cancelled"]);

function meetingStart(value: unknown) {
  // A date or a time without an offset doesn't identify an instant.
  if (typeof value !== "string" || !/^\d{4}-\d{2}-\d{2}T([01]\d|2[0-3]):\d{2}.*(Z|[+-]\d{2}:?\d{2})$/.test(value)) return null;
  const time = Date.parse(value);
  // Date.parse can silently roll a nonexistent day such as February 30 into March.
  if (!Number.isFinite(time) || new Date(value.slice(0, 10)).getUTCDate() !== Number(value.slice(8, 10))) return null;
  return time;
}

export function MeetingsPage() {
  const editor = useWorkspaceEditor("meetings");
  const { locale } = useI18n();
  const th = locale === "th";
  const startOrder = (value: unknown) => meetingStart(value) ?? Number.MAX_SAFE_INTEGER;
  return (
    <SharedDomainPage
      routeKey="meetings"
      endpoint="/api/v2/workspace/meetings"
      compareRows={(a, b) => startOrder(a.starts_at) - startOrder(b.starts_at)}
      recordHeading={th ? "รายละเอียดการประชุม" : "Meeting details"}
      columns={[
        { key: "title", label: "Meeting", render: ({ title }) => typeof title === "string" && title.trim() ? title : "—" },
        {
          key: "starts_at", label: "Starts At",
          render: ({ starts_at }) => meetingStart(starts_at) === null ? "—" : cellText("starts_at", starts_at, locale),
        },
        {
          key: "status", label: "Status",
          render: ({ room }) => typeof room === "string" && meetingStatuses.has(room) ? valueLabel(room, locale) : "—",
        },
        {
          key: "room", label: th ? "ห้องประชุม" : "Room",
          render: row => <>{typeof row.room_name === "string" && row.room_name.trim() ? row.room_name : typeof row.room === "string" && row.room.trim() && !meetingStatuses.has(row.room) ? row.room : "—"}{editor.details(row)}</>,
        },
        {
          key: "attendees_count", label: "Attendees",
          render: ({ attendees_count: count }) => typeof count === "number" && Number.isSafeInteger(count) && count >= 0 ? count : "—",
        },
      ]}
    >{editor.controls}</SharedDomainPage>
  );
}

// Course tracks (learning_module.sql); words for the lesson kind and status come from lib/labels.
const LEARN_TRACK: Record<string, { th: string; en: string }> = {
  product: { th: "ใช้งานโปรแกรม", en: "Using obserp" },
  ai_basics: { th: "พื้นฐาน AI", en: "AI basics" },
};

function lessonCount(course: LearnCourse) {
  return course.lesson_count ?? (Array.isArray(course.lessons) ? course.lessons.length : null);
}

export function LearnPage() {
  const { locale, routeTitle, t } = useI18n();
  const th = locale === "th";
  const { ready } = useAuthSession();
  const [selectedCourseId, setSelectedCourseId] = useState<string | null>(null);

  const learnQuery = useQuery({
    queryKey: ["module", "/api/v2/workspace/learn"],
    queryFn: () => fetchJSON<{ items: LearnCourse[] }>("/api/v2/workspace/learn"),
    enabled: ready,
    staleTime: 30_000,
    retry: false,
  });

  const loading = !ready || learnQuery.isPending;
  const courses = !loading && !learnQuery.isError ? learnQuery.data?.items ?? [] : [];
  const selectedCourse = courses.find((c) => c.id === selectedCourseId) ?? courses[0] ?? null;

  return (
    <section aria-labelledby="title-learn" className="space-y-4">
      <div className="cl-page-head">
        <div>
          <h1 id="title-learn" className="cl-page-title" data-testid="page-title">
            {routeTitle("learn")}
          </h1>
          <p className="cl-page-sub">
            {th ? "เลือกหลักสูตรเพื่อดูรายการบทเรียน" : "Select a course to see its lessons."}
          </p>
        </div>
        <button type="button" className="cl-btn" disabled={!ready || learnQuery.isFetching} onClick={() => void learnQuery.refetch()}>
          {t(learnQuery.isError ? "retry" : "refresh")}
        </button>
      </div>

      {loading ? (
        <div className="cl-card cl-page-sub" role="status" data-testid="loading-state">
          {t("loadingWorkspace")}
        </div>
      ) : learnQuery.isError ? (
        <p className="cl-card cl-page-sub" role="alert">{t(readErrorKey(learnQuery.error))}</p>
      ) : !courses.length ? (
        <p className="cl-card cl-page-sub" role="status">{th ? "ยังไม่มีหลักสูตรให้เลือก" : "No courses available."}</p>
      ) : (
        <div className="cl-grid">
          {courses.map((course) => {
            const title = th ? course.title_th || course.title : course.title_en || course.title;
            const isSelected = selectedCourse?.id === course.id;
            return (
              <div
                key={course.id}
                className={`cl-card space-y-2 ${isSelected ? "border-[var(--ring)]" : ""}`}
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="cl-badge whitespace-normal [overflow-wrap:anywhere]">{LEARN_TRACK[course.track]?.[locale] ?? valueLabel(course.track, locale)}</span>
                  {course.completion_pct != null && <span className="text-xs font-semibold tabular-nums">{course.completion_pct}%</span>}
                </div>
                <strong className="block text-base break-words">{title}</strong>
                {course.summary ? <p className="cl-page-sub text-xs break-words">{course.summary}</p> : null}
                {course.completion_pct != null && (
                  <div className="cl-meter-track">
                    <div className="cl-meter-fill" style={{ width: `${course.completion_pct}%` }} />
                  </div>
                )}
                <div className="flex flex-wrap items-center justify-between gap-2 pt-1 text-xs">
                  <span className="tabular-nums text-[var(--muted-ink)]">
                    <BookOpen size={13} className="mr-1 inline" />
                    {lessonCount(course) ?? "—"} {th ? "บทเรียน" : "lessons"}
                  </span>
                  {isSelected && <span className="cl-badge"><CheckCircle2 size={13} aria-hidden />{th ? "เลือกแล้ว" : "Selected"}</span>}
                  <button
                    type="button"
                    className="cl-btn cl-btn-primary"
                    aria-pressed={isSelected}
                    aria-controls="learn-syllabus"
                    aria-label={`${th ? "เลือกหลักสูตร" : "Select course"} ${title}`}
                    onClick={() => setSelectedCourseId(course.id)}
                  >
                    {th ? "เลือกหลักสูตร" : "Select course"}
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}

      {selectedCourse && <LearnSyllabus key={selectedCourse.id} course={selectedCourse} />}
    </section>
  );
}

function LearnSyllabus({ course }: { course: LearnCourse }) {
  const { locale } = useI18n();
  const th = locale === "th";
  const [openId, setOpenId] = useState<string | null>(null);
  const lessons = Array.isArray(course.lessons) ? course.lessons.filter(Boolean) : [];
  return (
    <section id="learn-syllabus" aria-labelledby="learn-course" className="cl-card space-y-2">
      <h2 id="learn-course" className="text-base font-semibold break-words" aria-live="polite">
        {th ? course.title_th || course.title : course.title_en || course.title}
      </h2>
      {!lessons.length && (
        <p className="cl-page-sub" role="status">
          {lessonCount(course) === 0
            ? (th ? "หลักสูตรนี้ยังไม่มีบทเรียน" : "This course has no lessons yet.")
            : (th ? "ไม่มีรายละเอียดบทเรียนสำหรับหลักสูตรนี้" : "Lesson details are unavailable for this course.")}
        </p>
      )}
      {lessons.map((lesson, idx) => {
        const title = (th ? lesson.title_th || lesson.title_en : lesson.title_en || lesson.title_th) || `${th ? "บทเรียน" : "Lesson"} ${idx + 1}`;
        // Starter courses also publish articles as video lessons with a text body.
        const readable = ["article", "interactive", "video"].includes(lesson.kind);
        const bodies = th ? [lesson.body_th, lesson.body_en] : [lesson.body_en, lesson.body_th];
        const body = bodies.find(text => typeof text === "string" && text.trim());
        const open = openId === lesson.id;
        const action = open ? (th ? "ปิดบทเรียน" : "Close lesson") : (th ? "เปิดอ่าน" : "Read lesson");
        return (
          <div key={lesson.id || idx} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[var(--border)] bg-[var(--stage)] p-2.5 text-sm [overflow-wrap:anywhere]">
            <div className="min-w-0">
              <span className="mr-2 font-semibold tabular-nums text-[var(--ring)]">{idx + 1}.</span>
              <span className="font-medium">{title}</span>
              <span className="ml-2 text-xs text-[var(--muted-ink)]">({th && lesson.kind === "article" ? "บทความ" : valueLabel(lesson.kind, locale)})</span>
            </div>
            {lesson.status && <span className="cl-badge">{valueLabel(lesson.status, locale)}</span>}
            {!readable ? (
              <span className="cl-page-sub">{th ? "หน้านี้ไม่รองรับบทเรียนประเภทนี้" : "This lesson type cannot be opened here."}</span>
            ) : typeof lesson.id !== "string" || !lesson.id.trim() ? (
              <span className="cl-page-sub">{th ? "ไม่มีรหัสบทเรียน" : "Lesson ID unavailable."}</span>
            ) : !body ? (
              <span className="cl-page-sub">{th ? "ไม่มีเนื้อหาให้อ่านในหน้านี้" : "No readable content is available here."}</span>
            ) : (
              <>
                <button type="button" className="cl-btn" aria-expanded={open} aria-label={`${action} ${title}`} onClick={() => setOpenId(open ? null : lesson.id)}>
                  {action}
                </button>
                {open && (
                  <div className="min-w-0 basis-full overflow-x-auto">
                    <p className="cl-page-sub">{th ? "อ่านได้เฉพาะข้อความ หน้านี้ไม่บันทึกความคืบหน้า" : "Text only. This page does not record progress."}</p>
                    <MarkdownView content={body} />
                  </div>
                )}
              </>
            )}
          </div>
        );
      })}
    </section>
  );
}

export function AiPage() {
  const { t } = useI18n();
  // The chat carries its own heading (h1#title-ai) in the header it shares with the AI drawer.
  return (
    <section aria-labelledby="title-ai" className="cl-ai-page">
      <Suspense fallback={<div className="cl-card cl-page-sub">{t("loadingWorkspace")}</div>}>
        <LazyAiChat />
      </Suspense>
    </section>
  );
}

export function OcrPage() {
  const [identify, setIdentify] = useState(false);
  useEffect(() => {
    const showScan = () => setIdentify(false);
    window.addEventListener("obserp:open-chat-scan", showScan);
    return () => window.removeEventListener("obserp:open-chat-scan", showScan);
  }, []);
  const { locale, routeTitle, t } = useI18n();
  const th = locale === "th";
  return (
    <section aria-labelledby="title-ocr" className="space-y-4">
      <div className="cl-page-head">
        <div>
          <h1 id="title-ocr" className="cl-page-title" data-testid="page-title">
            <ScanLine size={18} className="mr-2 inline" />
            {routeTitle("ocr")}
          </h1>
          <p className="cl-page-sub">{t("localPrivacyBadge")}</p>
        </div>
        <AccessLink to="/ai" className="cl-btn">
          <Sparkles size={14} />
          {th ? "ถาม AI" : "Ask AI"}
        </AccessLink>
      </div>
      <div className="cl-ai-tabs" role="group" aria-label={routeTitle("ocr")}>
        <button type="button" className={`cl-btn min-h-11${!identify ? " cl-btn-primary" : ""}`} aria-pressed={!identify} onClick={() => setIdentify(false)}>OCR</button>
        <button type="button" className={`cl-btn min-h-11${identify ? " cl-btn-primary" : ""}`} aria-pressed={identify} onClick={() => setIdentify(true)}>{th ? "ระบุวัตถุ / Object ID" : "Object ID"}</button>
      </div>
      <Suspense fallback={<div className="cl-card cl-page-sub">{t("loadingWorkspace")}</div>}>
        <div hidden={identify}><LazyOcrWorkbench /></div>
        {identify && <LazyObjectIdentify />}
      </Suspense>
    </section>
  );
}

export function DataFactoryRoutePage() {
  const { t } = useI18n();
  return (
    <Suspense fallback={<div className="cl-card cl-page-sub">{t("loadingWorkspace")}</div>}>
      <LazyKnowledgePage />
    </Suspense>
  );
}

export function RemoteControlPage() {
  const { routeTitle, t } = useI18n();
  const mobileExecutive = isNativeMobileShell();
  return (
    <section aria-labelledby="title-remote" className="space-y-3" data-testid="remote-page">
      {mobileExecutive ? (
        <h1 id="title-remote" className="sr-only" data-testid="page-title">
          {routeTitle("remote")}
        </h1>
      ) : (
        <div className="cl-page-head">
          <div>
            <h1 id="title-remote" className="cl-page-title" data-testid="page-title">
              {routeTitle("remote")}
            </h1>
          </div>
        </div>
      )}
      <Suspense fallback={<div className="cl-card cl-page-sub">{t("loadingWorkspace")}</div>}>
        <LazyRemoteServerDeck />
      </Suspense>
    </section>
  );
}
