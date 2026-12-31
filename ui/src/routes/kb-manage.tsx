import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { useEffect, useId, useLayoutEffect, useRef, useState, type FormEvent } from "react";
import { useAuthSession } from "../components/AuthGate";
import { MarkdownView } from "../components/ai/MarkdownView";
import { fetchJSON, HttpError } from "../lib/api";
import { storedLocale } from "../lib/i18n";
import { canOpenKbManage, KB_MANAGE_API, useKbManageContext, type KbManageContext } from "../lib/kbManage";
import "../styles/kb-manage.css";
import { refreshAfterChange } from "../lib/refreshAfterChange";
import {
  appendTranscriptSegment,
  suggestTitleFromTranscript,
  VoiceToKbButton,
} from "../components/ai/VoiceToKbButton";

// Item 72 W15 "จัดการคลังความรู้": authors write drafts, approvers review and publish,
// auditors read the audit trail. The server decides every permission (kb:* capabilities).

type Status = "draft" | "in_review" | "published" | "archived";
interface Article {
  id: string;
  title: string;
  body?: string;
  category: string;
  tags: string[];
  status: Status;
  department_id: string | null;
  confidentiality: "general" | "internal" | "confidential";
  audience_everyone: boolean;
  audience_roles: string[];
  audience_department_ids: string[];
  audience_branch_codes: string[];
  review_note: string | null;
  version: number;
  updated_at: string;
}
interface HistoryRow {
  version: number;
  action: string;
  actor_name: string;
  reason: string | null;
  changed_fields: string[];
  created_at: string;
}
interface AuditFeed {
  asks: { at: string; asker: string; question: string; refused: boolean; cited_article_ids: string[] }[];
  // title is null for an article outside the auditor's audience; only its level is shown.
  publishing: { at: string; title: string | null; confidentiality: Article["confidentiality"]; action: string; actor_name: string; reason: string | null }[];
}

const STATUS_TH: Record<Status, string> = { draft: "ร่าง", in_review: "รอตรวจ", published: "เผยแพร่แล้ว", archived: "เก็บถาวร" };
const CONF_TH = { general: "ทั่วไป", internal: "ภายใน", confidential: "ลับ" } as const;
const FIELD_TH: Record<string, string> = {
  title: "หัวข้อ", body: "เนื้อหา", category: "หมวดหมู่", tags: "แท็ก", department_id: "แผนก", confidentiality: "ระดับความลับ",
  audience_roles: "ผู้อ่าน", audience_branch_codes: "ผู้อ่าน", audience_department_ids: "ผู้อ่าน", audience_everyone: "ผู้อ่าน",
  suggested_question: "คำถามแนะนำ", status: "สถานะ", reviewer_id: "ผู้ตรวจ",
};
const fieldsTH = (fields: string[]) => [...new Set(fields.map((f) => FIELD_TH[f] ?? f))].join(", ");
const ACTION_TH: Record<string, string> = {
  create: "สร้างร่าง", edit: "แก้ไข", submit: "ส่งตรวจ", send_back: "ส่งกลับแก้ไข", publish: "เผยแพร่",
  unpublish: "ยกเลิกเผยแพร่", archive: "เก็บถาวร", audience: "ตั้งผู้อ่าน", widen: "ขยายผู้อ่าน (รอตรวจใหม่)",
};
const ROLE_TH: Record<string, string> = { owner: "เจ้าของกิจการ", admin: "ผู้ดูแลระบบ", member: "พนักงาน", accountant: "นักบัญชี" };
const ROLE_EN: Record<string, string> = { owner: "Owner", admin: "Administrator", member: "Member", accountant: "Accountant" };
type AudienceChoices = NonNullable<KbManageContext["audience"]>;

const send = <T,>(path: string, method: string, body: unknown) =>
  fetchJSON<T>(`${KB_MANAGE_API}${path}`, { method, body: JSON.stringify(body) });

interface Draft {
  id?: string;
  title: string;
  body: string;
  category: string;
  tags: string;
  department_id: string;
  confidentiality: Article["confidentiality"];
  everyone: boolean;
  audience_roles: string[];
  audience_department_ids: string[];
  audience_branch_codes: string[];
}
const emptyDraft = (dept = ""): Draft => ({
  title: "", body: "", category: "", tags: "", department_id: dept, confidentiality: "general",
  everyone: true, audience_roles: [], audience_department_ids: [], audience_branch_codes: [],
});
const toggle = (list: string[], v: string, on: boolean) => (on ? [...list, v] : list.filter((x) => x !== v));
const splitList = (s: string) => s.split(",").map((v) => v.trim()).filter(Boolean);

function sameDraft(a: Draft, b: Draft) {
  return (Object.keys(a) as (keyof Draft)[]).every(key => {
    const x = a[key], y = b[key];
    // Audience checkboxes have no ordering. A newly assigned article ID isn't an edit.
    if (key === "id" || x === y) return true;
    return Array.isArray(x) && Array.isArray(y) && x.length === y.length && x.every(v => y.includes(v));
  });
}

function Confirmation({ title, message, stay, proceed, onDecision }: {
  title: string;
  message: string;
  stay: string;
  proceed: string;
  onDecision: (confirmed: boolean) => void;
}) {
  const id = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const active = useRef(false);
  useLayoutEffect(() => {
    const el = dialog.current!;
    active.current = true;
    if (!el.open) el.showModal?.();
    return () => {
      active.current = false;
      if (el.open) el.close();
    };
  }, []);
  const decide = (confirmed: boolean) => {
    if (!active.current) return;
    active.current = false;
    if (dialog.current?.open) dialog.current.close();
    onDecision(confirmed);
  };
  return (
    <dialog ref={dialog} className="cl-card cl-record p-4" aria-labelledby={id} aria-describedby={id + "-message"}
      data-testid="kb-confirm" onCancel={e => { e.preventDefault(); decide(false); }}>
      <h2 id={id} className="font-semibold">{title}</h2>
      <p id={id + "-message"} className="my-3">{message}</p>
      <div className="kb-actions">
        <button type="button" className="cl-btn" autoFocus data-testid="kb-stay" onClick={() => decide(false)}>{stay}</button>
        <button type="button" className="cl-btn cl-btn-primary" data-testid="kb-proceed" onClick={() => decide(true)}>{proceed}</button>
      </div>
    </dialog>
  );
}

const STATUS_EN: Record<Status, string> = { draft: "Draft", in_review: "In review", published: "Published", archived: "Archived" };
const CONF_EN = { general: "General", internal: "Internal", confidential: "Confidential" };

// Match both spellings of Thai sara am without changing the displayed text.
const searchText = (text: string) => text.replaceAll("\u0e33", "\u0e4d\u0e32").toLowerCase();

// Only pass localized summary text here. The responses also contain IDs and unshown fields.
function matches(query: string, ...fields: string[]) {
  const term = searchText(query.trim());
  return !term || fields.some(field => searchText(field).includes(term));
}

type ReviewReason = { status: Status; text: string };
const lostAccess = (error: unknown) => error instanceof HttpError && [401, 403, 404, 410].includes(error.status);

function ListFilter({ name, th, label, query, onChange, count, total }: {
  name: string;
  th: boolean;
  label: string;
  query: string;
  onChange: (query: string) => void;
  count: number;
  total: number;
}) {
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const empty = total === 0 ? (th ? "ไม่มีรายการ" : "No entries") : (th ? "ไม่พบรายการที่ตรงกัน" : "No matches");
  return (
    <div className="cl-row my-2" data-testid={`kb-${name}-filter`}>
      <label htmlFor={id} className="font-semibold">{label}</label>
      <input ref={input} id={id} type="search" autoComplete="off" spellCheck={false} className="cl-input flex-1 basis-48"
        aria-describedby={`${id}-count`} value={query} onChange={e => onChange(e.target.value)} />
      {query && <button type="button" className="cl-btn" aria-label={`${th ? "ล้างคำค้น" : "Clear search"} · ${label}`}
        onClick={() => { onChange(""); input.current?.focus(); }}>
        {th ? "ล้างคำค้น" : "Clear search"}
      </button>}
      <span role="status" id={`${id}-count`}>
        {count === 0 && `${empty} · `}
        {th ? `${count} จาก ${total} รายการที่โหลดแล้ว` : `${count} of ${total} loaded`}
      </span>
    </div>
  );
}

export default function KbManagePage() {
  const ctx = useKbManageContext();
  const { session, ready } = useAuthSession();
  const identity = JSON.stringify([ready, session?.authenticated, session?.org_id, session?.user_id ?? session?.email,
    session?.session_id, session?.operating_site, session?.role, session?.roles, session?.permissions,
    session?.allowed_sites, session?.allowed_departments]);
  const qc = useQueryClient();
  // A failed refetch can leave an earlier author's context in the query result.
  const forbidden = ctx.error instanceof HttpError && ctx.error.status === 403;
  const perms = forbidden ? [] : ctx.data?.permissions ?? [];
  const canAuthor = perms.includes("kb:author");
  const canPublish = perms.includes("kb:publish");
  const canAudit = perms.includes("kb:audit");
  const th = storedLocale() === "th";
  const tabs = [
    ...(canAuthor ? [{ key: "mine", label: th ? "ร่างของฉัน" : "My drafts" }] : []),
    ...(canPublish ? [{ key: "review", label: th ? "รอตรวจ" : "In review" }, { key: "published", label: th ? "เผยแพร่แล้ว" : "Published" }] : []),
    ...(canAudit ? [{ key: "audit", label: th ? "บันทึกตรวจสอบ" : "Audit log" }] : []),
  ];
  const [tab, setTab] = useState<string | null>(null);
  const current = tabs.find(t => t.key === tab) ?? tabs[0];
  const activeTab = current?.key ?? "";
  const [query, setQuery] = useState("");
  const [reasons, setReasons] = useState(() => new Map<string, ReviewReason>());
  const [editing, setEditing] = useState<Draft | null>(null);
  const [autoStartVoice, setAutoStartVoice] = useState(false);
  const [loadingEditId, setLoadingEditId] = useState<string | null>(null);
  const [selected, setSelected] = useState<string | null>(null);
  const reason = selected ? reasons.get(selected) : undefined;
  const [error, setError] = useState<string | null>(null);
  const errorAlert = useRef<HTMLDivElement>(null);
  const activeTabButton = useRef<HTMLButtonElement>(null);
  const editRequest = useRef<AbortController | null>(null);
  useLayoutEffect(() => {
    setLoadingEditId(null);
    if (!canAuthor) setEditing(null);
    return () => editRequest.current?.abort();
  }, [selected, activeTab, canAuthor, editing]);

  const listing = useQuery({
    queryKey: ["kb", "manage", "articles"],
    queryFn: () => fetchJSON<{ articles: Article[] }>(`${KB_MANAGE_API}/articles`),
    enabled: canAuthor || canPublish,
  });
  const refresh = () => refreshAfterChange(qc, ["kb", "manage"]);
  function changeReason(id: string, draft?: ReviewReason) {
    setReasons(previous => {
      const next = new Map(previous);
      if (draft?.text) next.set(id, draft);
      else next.delete(id);
      return next;
    });
  }
  const act = useMutation({
    mutationFn: ({ id, action, body }: { id: string; action: string; body: unknown }) => send<Article>(`/articles/${id}/${action}`, "POST", body),
    onSuccess: (_, { action, id }) => {
      if (action === "archive" && id === selected) activeTabButton.current?.focus();
      setError(null);
      setSelected(current => current === id ? null : current);
      void refresh();
    },
    onError: (e: Error) => setError(e.message),
    onSettled: (_, error, { id }) => {
      if (!error || lostAccess(error)) changeReason(id);
    },
  });
  useEffect(() => {
    if (act.isError && act.variables.action === "archive" && act.variables.id === selected) errorAlert.current?.focus();
  }, [act.isError, act.variables, selected]);

  const articles = listing.isSuccess ? listing.data.articles ?? [] : [];
  const scoped = articles.filter((a) =>
    activeTab === "mine" ? a.status === "draft" || a.status === "in_review"
      : activeTab === "review" ? a.status === "in_review"
        : activeTab === "published" && a.status === "published");
  const summaries = scoped.map(a => ({
    article: a,
    status: (th ? STATUS_TH : STATUS_EN)[a.status],
    level: (th ? CONF_TH : CONF_EN)[a.confidentiality] + (a.audience_everyone ? (th ? " · ทุกคนในองค์กร" : " · Everyone in the organization") : ""),
    note: a.review_note ? (th ? "หมายเหตุผู้ตรวจ: " : "Reviewer note: ") + a.review_note : "",
  }));
  const shown = summaries.filter(({ article, status, level, note }) => matches(query, article.title, status, level, note));
  const selectedVisible = shown.some(({ article }) => article.id === selected);
  useLayoutEffect(() => {
    // Forget a tab removed by a context refresh, even if it becomes available again.
    setTab(previous => previous === activeTab ? previous : null);
    setQuery("");
    setSelected(null);
  }, [activeTab, identity, ctx.data, listing.isError, ctx.isError]);
  useLayoutEffect(() => {
    setReasons(new Map());
  }, [activeTab, identity, ctx.data, ctx.isError]);
  useLayoutEffect(() => {
    // A transient refetch failure hides every row. Only a successful list can confirm removal.
    if (listing.isError && !lostAccess(listing.error)) return;
    const statuses = new Map(listing.isSuccess ? listing.data.articles?.map(a => [a.id, a.status]) : []);
    setReasons(previous => new Map([...previous].filter(([id, draft]) => statuses.get(id) === draft.status)));
  }, [listing.data, listing.error, listing.isSuccess]);
  useLayoutEffect(() => {
    if (!selectedVisible) setSelected(null);
  }, [selectedVisible]);

  if (ctx.isLoading) return <section className="kb-manage"><p className="cl-page-sub">{th ? "กำลังโหลด…" : "Loading…"}</p></section>;
  // Only a 403 means no access; any other failure is shown as the error it is.
  if (ctx.isError && !forbidden) {
    return <section className="kb-manage"><p className="cl-page-sub" role="alert">{ctx.error.message}</p></section>;
  }
  if (forbidden || !canOpenKbManage(ctx.data)) {
    return (
      <section className="kb-manage" data-testid="kb-manage-forbidden">
        <h1 className="cl-page-title" data-testid="page-title">ไม่มีสิทธิ์เข้าถึง</h1>
        <p className="cl-page-sub">หน้านี้สำหรับผู้เขียน ผู้อนุมัติ และผู้ตรวจสอบคลังความรู้เท่านั้น</p>
      </section>
    );
  }

  return (
    <section className="kb-manage" data-testid="kb-manage">
      <header className="kb-head">
        <h1 className="cl-page-title" data-testid="page-title">จัดการคลังความรู้</h1>
        {canAuthor && !editing ? (
          <div className="kb-actions">
            <button type="button" className="cl-btn" data-testid="kb-new-voice" onClick={() => { setAutoStartVoice(true); setEditing(emptyDraft(ctx.data?.departments?.[0]?.id)); }}>
              {th ? "อัดเสียงเป็นข้อความ (Voice to KB) · เริ่มอัดทันที" : "Voice to KB · Start recording now"}
            </button>
            <button type="button" className="cl-btn cl-btn-primary" data-testid="kb-new" onClick={() => { setAutoStartVoice(false); setEditing(emptyDraft(ctx.data?.departments?.[0]?.id)); }}>
              + เขียนบทความ
            </button>
          </div>
        ) : null}
      </header>
      {error ? <div ref={errorAlert} tabIndex={-1} className="cl-auth-alert" role="alert" data-testid="kb-error">{error}</div> : null}

      {editing && canAuthor ? (
        <Editor
          draft={editing}
          autoStartVoice={autoStartVoice}
          departments={ctx.data?.departments}
          audience={ctx.data?.audience ?? { departments: [], branches: [], roles: [], reviewers: [] }}
          onCancel={() => { setAutoStartVoice(false); setEditing(null); }}
          onSaved={(saved) => { setAutoStartVoice(false); setEditing(saved); setError(null); void refresh(); }}
          onError={setError}
        />
      ) : !current ? (
        <p className="cl-page-sub" role="status">
          {th ? "ไม่มีแท็บสำหรับสิทธิ์ปัจจุบัน ต้องมีสิทธิ์เขียน อนุมัติ หรือตรวจสอบคลังความรู้"
            : "No tabs are available with your current permissions. You need author, publisher or audit access."}
        </p>
      ) : (
        <>
          <nav className="kb-tabs" role="tablist">
            {tabs.map((t) => (
              <button key={t.key} type="button" role="tab" aria-selected={activeTab === t.key} ref={activeTab === t.key ? activeTabButton : null}
                className={`kb-tab${activeTab === t.key ? " is-active" : ""}`} data-testid={`kb-tab-${t.key}`} onClick={() => setTab(t.key)}>
                {t.label}
              </button>
            ))}
          </nav>
          {activeTab !== "audit" && listing.isSuccess && (
            <ListFilter name="articles" th={th} label={`${th ? "ค้นหาบทความ" : "Search articles"} · ${current.label}`}
              query={query} onChange={setQuery} count={shown.length} total={summaries.length} />
          )}
          {activeTab === "audit" ? <AuditView th={th} /> : (
            <ul className="kb-list" data-testid="kb-list">
              {listing.isError ? <li className="cl-page-sub" role="alert">{th ? "โหลดบทความไม่สำเร็จ" : "Could not load articles"}</li>
                : listing.isPending ? <li className="cl-page-sub" role="status">{th ? "กำลังโหลด…" : "Loading…"}</li> : null}
              {shown.map(({ article: a, status, level, note }) => (
                <li key={a.id} className="kb-item cl-card focus-within:outline-2 focus-within:outline-[var(--ring)]" data-testid="kb-item" data-status={a.status}>
                  <button type="button" className="kb-item-title" aria-expanded={selected === a.id} onClick={() => setSelected(selected === a.id ? null : a.id)}>
                    <strong>{a.title}</strong>
                    <span className={`kb-badge kb-${a.status}`}>{status}</span>
                    <span className="kb-badge kb-conf">{level}</span>
                    <span className="ms-auto font-semibold">{selected === a.id
                      ? (th ? "ซ่อนรายละเอียด" : "Hide details") : (th ? "แสดงรายละเอียด" : "Show details")}</span>
                  </button>
                  {note && <p className="kb-note">{note}</p>}
                  {selected === a.id ? (
                    <ArticleActions
                      article={a}
                      th={th}
                      reason={reason?.status === a.status ? reason.text : ""}
                      onReasonChange={text => changeReason(a.id, { status: a.status, text })}
                      canAuthor={canAuthor}
                      canPublish={canPublish}
                      reviewers={ctx.data?.audience?.reviewers ?? []}
                      busy={act.isPending || loadingEditId !== null}
                      loadingEdit={loadingEditId === a.id}
                      onEdit={async () => {
                        const request = new AbortController();
                        editRequest.current = request;
                        setError(null);
                        setLoadingEditId(a.id);
                        try {
                          const full = await fetchJSON<Article>(`${KB_MANAGE_API}/articles/${a.id}`, { signal: request.signal });
                          if (request.signal.aborted) return;
                          setAutoStartVoice(false);
                          setEditing({
                            id: full.id, title: full.title, body: full.body ?? "", category: full.category, tags: (full.tags ?? []).join(", "),
                            department_id: full.department_id ?? "", confidentiality: full.confidentiality,
                            everyone: full.audience_everyone, audience_roles: full.audience_roles ?? [],
                            audience_department_ids: full.audience_department_ids ?? [], audience_branch_codes: full.audience_branch_codes ?? [],
                          });
                        } catch (err) {
                          if (!request.signal.aborted) setError(err instanceof Error ? err.message : "โหลดบทความไม่สำเร็จ");
                        } finally {
                          if (!request.signal.aborted) setLoadingEditId(null);
                        }
                      }}
                      onAction={(action, body) => act.mutate({ id: a.id, action, body })}
                    />
                  ) : null}
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </section>
  );
}

function draftPayload(d: Draft) {
  return {
    title: d.title, body: d.body, category: d.category, tags: splitList(d.tags), department_id: d.department_id || undefined,
    confidentiality: d.confidentiality, audience_everyone: d.everyone,
    audience_roles: d.everyone ? [] : d.audience_roles,
    audience_department_ids: d.everyone ? [] : d.audience_department_ids,
    audience_branch_codes: d.everyone ? [] : d.audience_branch_codes,
  };
}

type DraftField = "title" | "body" | "category" | "tags";
type DraftErrors = Partial<Record<DraftField, string>>;

function draftErrors(data: ReturnType<typeof draftPayload>, th: boolean): DraftErrors {
  // Match Go TrimSpace and rune limits without truncating UTF-16 pairs or changing the payload.
  const clean = (s: string) => s.replace(/^\p{White_Space}+|(\P{White_Space})\p{White_Space}+$/gu, "$1");
  const title = clean(data.title), body = clean(data.body), category = clean(data.category);
  const tags = data.tags.map(clean);
  const errors: DraftErrors = {};
  const control = (s: string) => [...s].some(c => c < " " || c === "\x7f");
  const noControls = th ? "กรุณาลบอักขระควบคุมออก" : "Remove control characters from this field.";
  if (!title) errors.title = th ? "กรุณากรอกหัวข้อ" : "Enter a title.";
  else if (control(title)) errors.title = noControls;
  else if ([...title].length > 200) errors.title = th ? "หัวข้อต้องไม่เกิน 200 ตัวอักษร" : "Use at most 200 characters for the title.";
  if (!body) errors.body = th ? "กรุณากรอกเนื้อหาบทความ" : "Enter the article body.";
  else if ([...body].length > 50000) errors.body = th ? "เนื้อหาต้องไม่เกิน 50,000 ตัวอักษร" : "Use at most 50,000 characters for the body.";
  if (control(category)) errors.category = noControls;
  else if ([...category].length > 80) errors.category = th ? "หมวดหมู่ต้องไม่เกิน 80 ตัวอักษร" : "Use at most 80 characters for the category.";
  if (tags.length > 20) errors.tags = th ? "ใส่แท็กได้ไม่เกิน 20 แท็ก" : "Use at most 20 tags.";
  else if (tags.some(control)) errors.tags = noControls;
  else if (tags.some(tag => !tag || [...tag].length > 40)) errors.tags = th ? "แต่ละแท็กต้องมี 1–40 ตัวอักษร" : "Use 1–40 characters per tag.";
  if (!Object.keys(errors).length && new TextEncoder().encode(JSON.stringify(data)).length > 128 * 1024) {
    errors.body = th ? "ขนาดร่างเกิน 128 KiB กรุณาลดขนาดเนื้อหา" : "This draft exceeds 128 KiB. Shorten the content.";
  }
  return errors;
}

function Editor({ draft, autoStartVoice = false, departments: choices, audience, onCancel, onSaved, onError }: {
  draft: Draft;
  autoStartVoice?: boolean;
  departments?: { id: string; name: string }[];
  audience: AudienceChoices;
  onCancel: () => void;
  onSaved: (remaining: Draft | null) => void;
  onError: (m: string) => void;
}) {
  const [d, setD] = useState(draft);
  const [preview, setPreview] = useState(false);
  const latest = useRef(draft);
  const [busy, setBusy] = useState(false);
  const saving = useRef(false);
  const th = (document.documentElement.lang || storedLocale()) === "th";
  const id = useId();
  const [errors, setErrors] = useState<DraftErrors>({});
  const fields = {
    title: useRef<HTMLInputElement>(null), body: useRef<HTMLTextAreaElement>(null),
    category: useRef<HTMLInputElement>(null), tags: useRef<HTMLInputElement>(null),
  };
  const focusError = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    focusError.current?.focus();
    focusError.current = null;
  }, [errors]);
  const validate = () => {
    const body = draftPayload(d);
    const issues = draftErrors(body, th);
    const first = (Object.keys(fields) as DraftField[]).find(name => issues[name]);
    if (!first) return body;
    focusError.current = fields[first].current;
    setErrors(issues);
    return null;
  };
  const feedback = (name: DraftField) => errors[name] && (
    <p id={id + name} className="kb-note kb-warn" role="alert">{errors[name]}</p>
  );
  const invalid = (name: DraftField) => errors[name] ? { "aria-invalid": true, "aria-describedby": id + name } : {};
  const dirty = !sameDraft(draft, d);
  const history = useRouter({ warn: false })?.history;
  const [confirming, setConfirming] = useState<"cancel" | "navigate" | null>(null);
  const canceling = confirming === "cancel";
  const cancelButton = useRef<HTMLButtonElement>(null);
  const navigation = useRef<((blocked: boolean) => void) | null>(null);
  useLayoutEffect(() => {
    if (!history || (!dirty && !busy)) return;
    // TanStack handles both popstate and beforeunload. Never replay a navigation after unmount.
    const unblock = history.block({
      enableBeforeUnload: true,
      blockerFn: () => {
        if (busy || canceling || navigation.current) return true;
        return new Promise<boolean>(resolve => {
          navigation.current = resolve;
          setConfirming("navigate");
        });
      },
    });
    return () => {
      unblock();
      navigation.current?.(true);
      navigation.current = null;
    };
  }, [history, dirty, busy, canceling]);

  const decide = (discard: boolean) => {
    setConfirming(null);
    if (!canceling) {
      navigation.current?.(!discard);
      navigation.current = null;
    } else if (discard) onCancel();
    else cancelButton.current?.focus();
  };
  const formRef = useRef<HTMLFormElement>(null);
  const autoStartedRef = useRef(false);
  useEffect(() => {
    if (!autoStartVoice || autoStartedRef.current) return;
    const btn = formRef.current?.querySelector?.<HTMLButtonElement>('[data-testid="voice-to-kb-btn"]');
    if (btn && !btn.disabled && btn.getAttribute("aria-pressed") !== "true") {
      autoStartedRef.current = true;
      btn.click?.();
    }
  }, [autoStartVoice]);
  const picked = d.audience_roles.length + d.audience_department_ids.length + d.audience_branch_codes.length;
  // Only general may go to everyone; internal and confidential name an audience.
  const departments = choices ?? [];
  const needsDepartment = !d.department_id && choices?.length === 0;
  const audienceMissing = (!d.everyone && picked === 0) || (d.confidentiality !== "general" && d.everyone);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || saving.current || audienceMissing || needsDepartment) return;
    const body = validate();
    if (!body) return;
    saving.current = true;
    setBusy(true);
    try {
      const saved = await (draft.id ? send<Article>(`/articles/${draft.id}`, "PUT", body) : send<Article>("/articles", "POST", body));
      // A transcript or keystroke may have arrived while the submitted snapshot was in flight.
      if (formRef.current) onSaved(sameDraft(d, latest.current) ? null : { ...d, id: draft.id ?? saved.id });
    } catch (err) {
      if (formRef.current) onError((err as Error).message);
    } finally {
      saving.current = false;
      setBusy(false);
    }
  };
  const set = (patch: Partial<Draft>) => {
    latest.current = { ...latest.current, ...patch };
    setD(latest.current);
    if (Object.keys(errors).length) setErrors(draftErrors(draftPayload(latest.current), th));
  };
  const onVoiceTranscript = (segment: string) => {
    set({
      title: suggestTitleFromTranscript(latest.current.title, segment),
      body: appendTranscriptSegment(latest.current.body, segment),
    });
  };
  const ownerLabel = th ? "แผนกเจ้าของบทความ" : "Owning department";
  const defaultOwner = th ? "ใช้แผนกเริ่มต้น" : "Use default department";
  const owner = departments.find(dep => dep.id === d.department_id);
  const unavailable = !!d.department_id && !owner;
  const unavailableLabel = th ? "แผนกที่เลือกไม่อยู่ในรายการ" : "Selected department unavailable";
  const ownerSummary = unavailable ? unavailableLabel : owner?.name
    ?? (th ? "แผนกเริ่มต้น (ไม่ทราบชื่อแผนก)" : "Default department (name unavailable)");
  const levelLabel = th ? "ระดับความลับ" : "Confidentiality";
  const levels = th ? CONF_TH : CONF_EN;
  const audienceLabel = th ? "กลุ่มผู้อ่านที่ต้องการ" : "Intended audience";
  const everyoneLabel = th ? "ทุกคนในองค์กร" : "Everyone in the organization";
  const groups = [
    { key: "audience_department_ids", title: th ? "แผนก" : "Department", testid: "kb-aud-dept",
      options: (audience.departments ?? []).map(x => ({ value: x.id, label: x.name })) },
    { key: "audience_branch_codes", title: th ? "สาขา" : "Branch", testid: "kb-aud-branch",
      options: (audience.branches ?? []).map(x => ({ value: x.code, label: `${x.name} (${x.code})` })) },
    { key: "audience_roles", title: th ? "บทบาท" : "Role", testid: "kb-aud-role",
      options: (audience.roles ?? []).map(r => ({ value: r, label: (th ? ROLE_TH : ROLE_EN)[r] ?? r })) },
  ] as const;
  const hasGroups = groups.some(group => group.options.length);
  const noGroups = th ? "ไม่มีกลุ่มผู้อ่านให้เลือก" : "No groups are available to select.";
  const chooseGroups = th ? `ยกเลิก “${everyoneLabel}” เพื่อเลือกกลุ่มผู้อ่าน` : `Clear “${everyoneLabel}” to choose groups.`;
  const missingGroup = hasGroups ? (th ? "เลือกผู้อ่านอย่างน้อยหนึ่งกลุ่ม" : "Select at least one group.") : noGroups;
  const everyoneHelp = hasGroups ? chooseGroups : noGroups;
  // Resolve names only from current choices. Unlisted selections still belong to the draft.
  const selected: string[] = [];
  let hasUnavailable = false;
  for (const { key, title, options } of groups) {
    const unmatched = new Set(d[key]);
    for (const { value, label } of options) {
      if (unmatched.delete(value)) selected.push(`${title} · ${label}`);
    }
    if (unmatched.size) hasUnavailable = true;
  }
  if (hasUnavailable) selected.push(th ? "ไม่สามารถแสดงบางกลุ่มที่เลือกได้" : "Some selections are unavailable");
  const audienceSummary = d.everyone ? everyoneLabel : selected.join(", ") || (th ? "ยังไม่ได้เลือกกลุ่ม" : "No group selected");
  return (
    <form ref={formRef} className="kb-editor cl-card" noValidate onInvalid={e => { e.preventDefault(); validate(); }}
      onSubmit={submit} data-testid="kb-editor" data-auto-start-voice={autoStartVoice ? "true" : undefined}>
      <VoiceToKbButton onTranscript={onVoiceTranscript} disabled={busy} />
      <div>
        <label>{th ? "หัวข้อ (จำเป็น)" : "Title (required)"}
          <input ref={fields.title} {...invalid("title")} className="cl-input" required value={d.title} onChange={(e) => set({ title: e.target.value })} data-testid="kb-title" />
        </label>
        {feedback("title")}
      </div>
      <div>
        <label>{th ? "เนื้อหา Markdown (จำเป็น)" : "Markdown body (required)"}
          <textarea ref={fields.body} {...invalid("body")} className="cl-input" required rows={8} value={d.body} onChange={(e) => set({ body: e.target.value })} data-testid="kb-body" />
        </label>
        {feedback("body")}
        <p className="kb-note" id={id + "format"}>
          {th ? "ตัวอย่าง Markdown ใช้ # หัวข้อ, **ตัวหนา** หรือ - รายการ" : "Markdown examples include # Heading, **bold** and - list item."}
        </p>
      </div>
      <div className="kb-actions">
        <button type="button" className="cl-btn" data-testid="kb-preview-toggle" aria-expanded={preview}
          aria-describedby={id + "format"} aria-controls={preview ? id + "preview" : undefined} onClick={() => setPreview(!preview)}>
          {preview ? (th ? "ซ่อนตัวอย่าง Markdown" : "Hide Markdown preview") : (th ? "ดูตัวอย่าง Markdown" : "Show Markdown preview")}
        </button>
      </div>
      {preview && (
        <section id={id + "preview"} data-testid="kb-preview" className="kb-audience min-w-0 overflow-x-auto" aria-label={th ? "ตัวอย่าง Markdown" : "Markdown preview"}>
          {d.body.trim() ? <MarkdownView content={d.body} /> : <p className="kb-note">{th ? "กรอกเนื้อหาเพื่อดูตัวอย่าง" : "Enter the body to see a preview."}</p>}
        </section>
      )}
      <div className="kb-grid">
        <div>
          <label>{th ? "หมวดหมู่" : "Category"}
            <input ref={fields.category} {...invalid("category")} className="cl-input" value={d.category} onChange={(e) => set({ category: e.target.value })} data-testid="kb-category" />
          </label>
          {feedback("category")}
        </div>
        <div>
          <label>{th ? "แท็ก (คั่นด้วย ,)" : "Tags (comma-separated)"}
            <input ref={fields.tags} {...invalid("tags")} className="cl-input" value={d.tags} onChange={(e) => set({ tags: e.target.value })} data-testid="kb-tags" />
          </label>
          {feedback("tags")}
        </div>
        <label>{ownerLabel}
          <select className="cl-input" value={unavailable ? "unavailable" : d.department_id} onChange={(e) => set({ department_id: e.target.value })} data-testid="kb-department">
            {unavailable && <option disabled value="unavailable">{unavailableLabel}</option>}
            <option value="">{defaultOwner}</option>
            {departments.map((dep) => <option key={dep.id} value={dep.id}>{dep.name}</option>)}
          </select>
        </label>
        <label>{levelLabel}
          <select className="cl-input" value={d.confidentiality} onChange={(e) => set({ confidentiality: e.target.value as Draft["confidentiality"] })} data-testid="kb-confidentiality">
            {Object.entries(levels).map(([k, label]) => <option key={k} value={k}>{label}</option>)}
          </select>
        </label>
      </div>
      <fieldset className="kb-audience" data-testid="kb-audience">
        <legend>{audienceLabel}</legend>
        <label className="kb-check">
          <input type="checkbox" checked={d.everyone} onChange={(e) => set({ everyone: e.target.checked })} data-testid="kb-everyone" />
          {everyoneLabel}
        </label>
        {d.everyone && !audienceMissing && <p className="kb-note">{everyoneHelp}</p>}
        {!d.everyone && (
          <>
            <p className="kb-note">{th ? "กลุ่มเป้าหมายคือผู้ที่อยู่ในกลุ่มใดกลุ่มหนึ่งที่เลือก" : "The intended audience includes members of any selected group."}</p>
            {groups.map(({ key, ...group }) => (
              <AudienceGroup key={key} {...group} selected={d[key]} onChange={v => set({ [key]: v })} />
            ))}
          </>
        )}
        {audienceMissing ? (
          <p className="kb-note kb-warn" role="alert" data-testid="kb-audience-missing">
            {d.everyone ? (th ? `ระดับ${levels[d.confidentiality]}ต้องระบุกลุ่มผู้อ่าน ${everyoneHelp}`
              : `${levels[d.confidentiality]} requires a specific group. ${everyoneHelp}`) : missingGroup}
          </p>
        ) : null}
      </fieldset>
      <section className="kb-audience" id={id + "summary"} data-testid="kb-draft-summary">
        <strong>{th ? "ตรวจสอบก่อนบันทึกร่าง" : "Check before saving"}</strong>
        {needsDepartment ? (
          <p className="kb-note kb-warn" role="alert">{th
            ? "ยังบันทึกร่างไม่ได้ โปรดให้ผู้ดูแลกำหนดแผนกที่คุณเขียนบทความได้ คัดลอกข้อความไว้ก่อนออกจากหน้านี้"
            : "Cannot save this draft yet. Ask an administrator to assign you a department for writing articles. Copy your text before leaving."}</p>
        ) : <div>{ownerLabel} · {ownerSummary}</div>}
        <div>{levelLabel} · {levels[d.confidentiality]}</div>
        <div>{audienceLabel} · {audienceSummary}</div>
        <p className="kb-note">{th ? "แผนกเจ้าของบทความไม่ได้จำกัดกลุ่มผู้อ่าน การบันทึกร่างยังไม่เผยแพร่บทความ"
          : "The owning department does not limit the audience. Saving a draft does not publish the article."}</p>
      </section>
      <div className="kb-actions">
        <button type="submit" className="cl-btn cl-btn-primary" disabled={busy || audienceMissing || needsDepartment} data-testid="kb-save"
          aria-describedby={id + "summary"}>{th ? "บันทึกร่าง" : "Save draft"}</button>
        <button type="button" className="cl-btn" ref={cancelButton} disabled={busy}
          onClick={() => dirty ? setConfirming("cancel") : onCancel()}>{th ? "ยกเลิก" : "Cancel"}</button>
        {busy ? <span role="status">{th ? "กำลังบันทึกร่าง กรุณารอก่อนออกจากหน้านี้" : "Saving draft. Wait before leaving this page."}</span> : null}
      </div>
      {confirming ? (
        <Confirmation title="ทิ้งการแก้ไขหรือไม่?" message="การแก้ไขที่ยังไม่ได้บันทึกจะหายไป"
          stay="แก้ไขต่อ" proceed="ทิ้งการแก้ไข" onDecision={decide} />
      ) : null}
    </form>
  );
}

function AudienceGroup({ title, testid, options, selected, onChange }: {
  title: string;
  testid: string;
  options: { value: string; label: string }[];
  selected: string[];
  onChange: (v: string[]) => void;
}) {
  if (options.length === 0) return null;
  return (
    <div className="kb-aud-group" role="group" aria-label={title}>
      <span className="kb-aud-title">{title}</span>
      <div className="kb-aud-options">
        {options.map((o) => (
          <label key={o.value} className="kb-chip">
            <input type="checkbox" checked={selected.includes(o.value)} onChange={(e) => onChange(toggle(selected, o.value, e.target.checked))}
              data-testid={`${testid}-${o.value}`} />
            {o.label}
          </label>
        ))}
      </div>
    </div>
  );
}

function ArticleActions({ article, th, reason, onReasonChange, canAuthor, canPublish, reviewers, busy, loadingEdit = false, onEdit, onAction }: {
  article: Article;
  th: boolean;
  reason: string;
  onReasonChange: (text: string) => void;
  canAuthor: boolean;
  canPublish: boolean;
  reviewers: { id: string; name: string }[];
  busy: boolean;
  loadingEdit?: boolean;
  onEdit: () => void;
  onAction: (action: string, body: unknown) => void;
}) {
  const [reviewer, setReviewer] = useState("");
  const [archiving, setArchiving] = useState(false);
  const archiveButton = useRef<HTMLButtonElement>(null);
  const history = useQuery({
    queryKey: ["kb", "manage", "history", article.id],
    queryFn: () => fetchJSON<HistoryRow[]>(`${KB_MANAGE_API}/articles/${article.id}/history`),
  });
  const s = article.status;
  const needsReason = canPublish && (s === "in_review" || s === "published");
  return (
    <div className="kb-detail">
      {needsReason ? (
        <label>{s === "in_review"
          ? (th ? "เหตุผลที่ส่งกลับแก้ไข (จำเป็น)" : "Reason for sending back (required)")
          : (th ? "เหตุผลที่ยกเลิกเผยแพร่ (จำเป็น)" : "Reason for unpublishing (required)")}
          <textarea className="cl-input" rows={2} maxLength={1000} autoComplete="off" disabled={busy}
            value={reason} onChange={(e) => onReasonChange(e.target.value)} data-testid="kb-reason" />
        </label>
      ) : null}
      <div className="kb-actions">
        {canAuthor && s === "draft" ? (
          <>
            {article.confidentiality === "confidential" ? (
              // A confidential article is read outside its audience only by the reviewer named here.
              <label>ผู้ตรวจ (บทความลับ)
                <select className="cl-input" value={reviewer} onChange={(e) => setReviewer(e.target.value)} data-testid="kb-reviewer">
                  <option value="">ผู้อนุมัติที่อยู่ในกลุ่มผู้อ่าน</option>
                  {reviewers.map((r) => <option key={r.id} value={r.id}>{r.name}</option>)}
                </select>
              </label>
            ) : null}
            <button type="button" className="cl-btn" disabled={busy} onClick={onEdit} data-testid="kb-edit">{loadingEdit ? "กำลังโหลด…" : "แก้ไข"}</button>
            <button type="button" className="cl-btn cl-btn-primary" disabled={busy}
              onClick={() => onAction("submit", reviewer ? { reviewer_id: reviewer } : {})} data-testid="kb-submit">ส่งตรวจ</button>
          </>
        ) : null}
        {canPublish && s === "in_review" ? (
          <>
            <button type="button" className="cl-btn cl-btn-primary" disabled={busy} onClick={() => onAction("publish", {})} data-testid="kb-publish">{th ? "เผยแพร่" : "Publish"}</button>
            <button type="button" className="cl-btn" disabled={busy || !reason.trim()} onClick={() => onAction("send_back", { reason })} data-testid="kb-send-back">{th ? "ส่งกลับแก้ไข" : "Send back"}</button>
          </>
        ) : null}
        {canPublish && s === "published" ? (
          <button type="button" className="cl-btn" disabled={busy || !reason.trim()} onClick={() => onAction("unpublish", { reason })} data-testid="kb-unpublish">{th ? "ยกเลิกเผยแพร่" : "Unpublish"}</button>
        ) : null}
        {canPublish && s !== "archived" ? (
          <>
            <button type="button" className="cl-btn" ref={archiveButton} disabled={busy} onClick={() => setArchiving(true)} data-testid="kb-archive">เก็บถาวร</button>
            {archiving && !busy ? (
              <Confirmation title="เก็บบทความถาวรหรือไม่?" message={`“${article.title}” จะถูกนำออกจากรายการนี้`}
                stay="ยกเลิก" proceed="ยืนยันเก็บถาวร" onDecision={confirmed => {
                  setArchiving(false);
                  if (confirmed) onAction("archive", {});
                  else archiveButton.current?.focus();
                }} />
            ) : null}
          </>
        ) : null}
      </div>
      <ol className="kb-history" data-testid="kb-history">
        {(history.data ?? []).map((h) => (
          <li key={h.version}>
            <span>{new Date(h.created_at).toLocaleString("th-TH")}</span> · <strong>{ACTION_TH[h.action] ?? h.action}</strong> · {h.actor_name || "—"}
            {h.changed_fields?.length ? <> · แก้ไข: {fieldsTH(h.changed_fields)}</> : null}
            {h.reason ? <> · “{h.reason}”</> : null}
          </li>
        ))}
      </ol>
    </div>
  );
}

const ACTION_EN: Record<string, string> = {
  send_back: "Sent back for edits", publish: "Published", unpublish: "Unpublished", archive: "Archived",
  audience: "Audience set", widen: "Audience widened (review required)",
};

function AuditList({ name, th, label, rows }: {
  name: string;
  th: boolean;
  label: string;
  rows: { heading: string; detail: string; at: string; date: string; reason?: string }[];
}) {
  const [query, setQuery] = useState("");
  const shown = rows.filter(row => matches(query, row.heading, row.detail, row.date, row.reason ?? ""));
  return (
    <>
      <ListFilter name={name} th={th} label={label} query={query} onChange={setQuery} count={shown.length} total={rows.length} />
      <ul className="kb-list">
        {shown.map((row, i) => (
          <li key={i} className="kb-item cl-card text-base leading-relaxed text-[var(--ink-strong)]">
            <div><strong>{row.heading}</strong> · {row.detail}</div>
            <time dateTime={row.at}>{row.date}</time>
            {row.reason && <p>{row.reason}</p>}
          </li>
        ))}
      </ul>
    </>
  );
}

function AuditView({ th }: { th: boolean }) {
  const questions = useRef<HTMLHeadingElement>(null);
  const feed = useQuery({ queryKey: ["kb", "manage", "audit"], queryFn: () => fetchJSON<AuditFeed>(`${KB_MANAGE_API}/audit`) });
  if (feed.isError) return <div className="cl-card space-y-2" role="alert">
    <p>{th ? "โหลดบันทึกตรวจสอบไม่สำเร็จ" : "Could not load the audit log"}</p>
    <button type="button" className="cl-btn" data-testid="kb-audit-retry" onClick={() => void feed.refetch()}>{th ? "ลองใหม่" : "Retry"}</button>
  </div>;
  if (!feed.data) return <p className="cl-page-sub" role="status">{th ? "กำลังโหลด…" : "Loading…"}</p>;
  const date = (at: string) => new Date(at).toLocaleString(th ? "th-TH" : "en-US");
  const publishing = (feed.data.publishing ?? []).map(p => {
    const title = p.title ?? (th ? `บทความ${CONF_TH[p.confidentiality]} (ไม่แสดงหัวข้อ)`
      : `${CONF_EN[p.confidentiality]} article (title withheld)`);
    return {
      heading: (th ? ACTION_TH : ACTION_EN)[p.action] ?? (th ? "การเปลี่ยนแปลง" : "Change"),
      detail: `${title} · ${p.actor_name || "—"}`,
      at: p.at, date: date(p.at),
      reason: p.reason ? (th ? "เหตุผล: " : "Reason: ") + p.reason : "",
    };
  });
  const asks = (feed.data.asks ?? []).map(q => {
    const count = q.cited_article_ids?.length ?? 0;
    const result = q.refused ? (th ? "ไม่พบคำตอบ" : "No answer found")
      : (th ? `อ้างอิง ${count} บทความ` : `${count} ${count === 1 ? "article" : "articles"} cited`);
    return {
      heading: q.question || "—",
      detail: `${th ? "ผู้ถาม" : "Asker"} #${q.asker} · ${result}`,
      at: q.at, date: date(q.at),
    };
  });
  return (
    <section className="kb-audit" data-testid="kb-audit">
      <div className="cl-row justify-between">
        <p>{th ? "สรุปสำหรับอ่านอย่างเดียว ไม่มีรายละเอียดเพิ่มเติม" : "Read-only summaries. No further details."}</p>
        <button type="button" className="cl-btn" onClick={() => questions.current?.focus()}>
          {th ? "ไปที่คำถามที่ถาม AI" : "Jump to AI questions"}
        </button>
      </div>
      <h2>{th ? "ประวัติการเผยแพร่" : "Publication history"}</h2>
      <AuditList name="publishing" th={th} label={th ? "ค้นหาในประวัติการเผยแพร่" : "Search publication history"} rows={publishing} />
      <h2 ref={questions} tabIndex={-1} className="scroll-mt-24">{th ? "คำถามที่ถาม AI (ปิดบังข้อมูลแล้ว)" : "AI questions (redacted)"}</h2>
      <AuditList name="questions" th={th} label={th ? "ค้นหาในคำถามที่ถาม AI" : "Search AI questions"} rows={asks} />
    </section>
  );
}
