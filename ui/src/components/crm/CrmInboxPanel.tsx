import { workspaceFetch } from "../../lib/workspaceFetch";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Copy, Link2, MessageSquare, RefreshCw, Send, ShieldAlert } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { useAccess, useAuthSession } from "../AuthGate";
import { useToast } from "../ToastProvider";
import { fetchJSON, HttpError } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { valueLabel } from "../../lib/labels";

export interface InboxConnectionMeta {
  id?: string;
  configured?: boolean;
  enabled: boolean;
  status: "not_configured" | "configured" | "connected" | "error";
  webhook_key?: string;
  revision?: string;
  tested_at?: string | null;
  error_code?: string | null;
  app_id?: string;
  config_id?: string;
  verify_token?: string;
  page_id?: string;
  page_name?: string;
  instagram_id?: string;
  instagram_username?: string;
  has_app_secret?: boolean;
  has_page_token?: boolean;
  has_env_app?: boolean;
}

export interface InboxThreadSummary {
  id: string;
  title: string;
  status: "open" | "pending" | "closed";
  updated_at: string;
  unread: boolean;
  identity_id?: string;
  connection_id?: string;
  platform: "fb" | "ig" | "line";
  assigned_to?: string;
  user_id?: string;
  display_name?: string;
  last_message: string;
  last_direction: string;
  last_message_at: string | null;
}

interface InboxOverviewResponse {
  org_id: string;
  can_manage: boolean;
  meta: InboxConnectionMeta;
  threads: InboxThreadSummary[];
  quick_replies: { id: string; title: string; body: string }[];
  tailscale_origin: string;
  tailscale_ready: boolean;
  callback_urls: { local: string; tailscale: string };
}

interface InboxThreadDetailResponse {
  thread: Pick<InboxThreadSummary, "id" | "title" | "status" | "updated_at" | "assigned_to">;
  identities: { id: string; user_id: string; conversation_id: string; display_name: string; platform: string }[];
  messages: { id: string; direction: "in" | "out"; kind: string; body: string; delivery: string; happened_at: string }[];
  notes: { id: string; body: string; created_at: string }[];
}

type InboxCommand =
  | { command: "note"; thread_id: string; body: string }
  | { command: "update"; thread_id: string; status: string; assigned_to?: string }
  | { command: "quick_reply"; title: string; body: string };

interface PagePickCandidate {
  id: string;
  name: string;
  instagram_id?: string;
  instagram_username?: string;
}

interface OAuthResult {
  status?: string;
  pick_token?: string;
  pages?: PagePickCandidate[];
  page_name?: string;
  message?: string;
}

// The server scopes every overview by site. Team approval additionally allows another agent's assigned threads.
export function useInboxGrants() {
  const { session } = useAuthSession();
  const access = useAccess();
  const canWrite = !access.legacy && access.can("crm_inbox", "create");
  const canManageTeam = !access.legacy && access.can("crm_inbox", "approve");
  const userId = session?.user_id;
  const visible = useCallback((thread: { assigned_to?: string }) => (
    canManageTeam || !thread.assigned_to || thread.assigned_to === userId
  ), [canManageTeam, userId]);
  return { canWrite, canManageTeam, visible, userId, scope: [session?.org_id, userId, session?.allowed_sites, canManageTeam] };
}

export function MarkInboxRead({ threadId }: { threadId: string }) {
  const { locale } = useI18n();
  const cache = useQueryClient();
  const mark = useMutation({
    mutationFn: () => fetchJSON("/api/v2/commercial/inbox/command", {
      method: "POST", body: JSON.stringify({ command: "read", thread_id: threadId }),
    }),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["commercial", "inbox", "overview"] }),
  });
  return <>
    <button type="button" className="cl-btn" disabled={mark.isPending} onClick={() => mark.mutate()}>
      {locale === "th" ? "ทำเครื่องหมายว่าอ่านแล้ว" : "Mark as read"}
    </button>
    {mark.isError && <span role="alert">{mark.error.message}</span>}
  </>;
}

interface InboxDraft {
  target: string;
  threadId: string;
  identityId?: string;
  kind: "reply" | "note";
  text: string;
}

function inboxTarget(workspace: string, row: InboxThreadSummary) {
  return JSON.stringify([workspace, row.id, row.platform, row.identity_id, row.connection_id, row.user_id]);
}

function transientRefresh(error: Error | null) {
  return error instanceof HttpError
    ? error.status >= 500 || error.status === 408 || error.status === 429
    : error instanceof TypeError; // Network failure from fetch, never a workspace AbortError.
}

export function CrmInboxPanel({
  initialSection = "inbox",
  onSectionChange,
}: {
  initialSection?: "inbox" | "channels";
  onSectionChange?: (section: "inbox" | "channels") => void;
}) {
  const { locale } = useI18n();
  const th = locale === "th";
  const { ready, session } = useAuthSession();
  const { canWrite, canManageTeam, visible, userId, scope } = useInboxGrants();
  const workspace = JSON.stringify([...scope, session?.operating_site, session?.session_id, canWrite]);
  const { pushToast } = useToast();
  const queryClient = useQueryClient();

  const [section, setSection] = useState<"inbox" | "channels">(initialSection);
  const [selection, setSelection] = useState<string | null>();
  const [statusFilter, setStatusFilter] = useState<"all" | "open" | "pending" | "closed">("all");
  const [searchText, setSearchText] = useState("");
  const [drafts, setDrafts] = useState<InboxDraft[]>([]);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  // Meta config form state
  const [appId, setAppId] = useState("1109462245209840");
  const [appSecret, setAppSecret] = useState("");
  const [configId, setConfigId] = useState("2550135045508257");
  const [directOpen, setDirectOpen] = useState(false);
  const [pageId, setPageId] = useState("");
  const [pageAccessToken, setPageAccessToken] = useState("");
  const [formHydrated, setFormHydrated] = useState(false);

  // Multi-page OAuth picker state
  const [pickToken, setPickToken] = useState<string | null>(null);
  const [pickPages, setPickPages] = useState<PagePickCandidate[]>([]);
  const [oauthWorking, setOauthWorking] = useState(false);
  const [pollToken, setPollToken] = useState("");
  const popupRef = useRef<Window | null>(null);
  const oauthHandledRef = useRef(false);

  useEffect(() => {
    setSection(initialSection);
  }, [initialSection]);

  const overviewQuery = useQuery({
    queryKey: ["commercial", "inbox", "overview", ...scope, session?.operating_site, session?.session_id],
    queryFn: () => fetchJSON<InboxOverviewResponse>("/api/v2/commercial/inbox/overview"),
    enabled: ready,
    staleTime: 10_000,
    retry: false,
  });

  useEffect(() => {
    const m = overviewQuery.data?.meta;
    if (!m || formHydrated) return;
    if (m.app_id) setAppId(m.app_id);
    if (m.config_id) setConfigId(m.config_id);
    if (m.page_id) setPageId(m.page_id);
    setFormHydrated(true);
  }, [overviewQuery.data?.meta, formHydrated]);

  const threads = useMemo(() => (overviewQuery.data?.threads ?? []).filter(visible), [overviewQuery.data?.threads, visible]);
  const sameScope = Boolean(ready && session?.authenticated && session.org_id && session.user_id
    && overviewQuery.data?.org_id === session.org_id);
  const inboxReady = sameScope && overviewQuery.isSuccess;
  // A failed refresh may preserve local work, but only a successful overview can show it.
  const retainInbox = inboxReady || (sameScope && overviewQuery.isRefetchError && transientRefresh(overviewQuery.error));
  const selected = useMemo(() => retainInbox && selection
    ? threads.find(t => inboxTarget(workspace, t) === selection) : undefined, [retainInbox, selection, threads, workspace]);
  const activeThreadId = selected?.id;

  // Only the initial load chooses a conversation. Losing a selection must never open another one.
  useEffect(() => {
    if (selection === undefined && inboxReady) {
      setSelection(threads.length ? inboxTarget(workspace, threads[0]) : null);
    } else if (selection && !selected) {
      setSelection(null);
    }
  }, [selection, selected, inboxReady, threads, workspace]);

  // Opening a detail can mark it read. Keep the query independent of local filters.
  const threadQuery = useQuery({
    queryKey: ["commercial", "inbox", "thread", activeThreadId, ...scope, session?.operating_site, session?.session_id],
    queryFn: () =>
      fetchJSON<InboxThreadDetailResponse>(
        `/api/v2/commercial/inbox/thread?thread_id=${encodeURIComponent(activeThreadId ?? "")}`,
      ),
    enabled: inboxReady && Boolean(activeThreadId) && section === "inbox",
    staleTime: 5_000,
    retry: false,
  });

  const finishLogin = useCallback((payload: OAuthResult) => {
    if (payload.status === "choose_page" && payload.pick_token && payload.pages) {
      setPickToken(payload.pick_token);
      setPickPages(payload.pages);
      pushToast(th ? "เลือกเพจที่ต้องการผูกกับระบบ" : "Choose a Facebook Page to bind", "info");
    } else if (payload.status === "connected") {
      setPickToken(null);
      setPickPages([]);
      pushToast(th ? `เชื่อมต่อเพจ ${payload.page_name || ""} สำเร็จแล้ว` : `Connected Page ${payload.page_name || ""}`, "success");
      void queryClient.invalidateQueries({ queryKey: ["commercial", "inbox", "overview"] });
    } else {
      pushToast(payload.message || (th ? "เชื่อมต่อ Facebook ไม่สำเร็จ" : "Facebook login did not complete"), "error");
    }
  }, [pushToast, queryClient, th]);

  const closePopup = useCallback(() => {
    popupRef.current?.close();
    popupRef.current = null;
  }, []);
  useEffect(() => closePopup, [closePopup]);

  useEffect(() => {
    if (!ready || !pollToken) return;
    const controller = new AbortController();
    const deadline = Date.now() + 10 * 60_000;
    let timer: number;
    async function poll() {
      try {
        const response = await workspaceFetch(`/api/v2/commercial/inbox/meta/poll?poll_token=${encodeURIComponent(pollToken)}`, {
          credentials: "same-origin", signal: controller.signal,
        });
        const result: OAuthResult = await response.json();
        if (controller.signal.aborted) return;
        if (!response.ok || result.status !== "pending") {
          closePopup();
          setPollToken("");
          finishLogin(response.ok ? result : { status: "error", message: result.message });
          return;
        }
      } catch {
        if (controller.signal.aborted) return;
      }
      if (Date.now() >= deadline) {
        closePopup();
        setPollToken("");
        pushToast(th ? "หมดเวลารอ Facebook กรุณาเชื่อมต่อใหม่" : "Facebook login timed out. Try again.", "error");
        return;
      }
      timer = window.setTimeout(poll, 1200);
    }
    void poll();
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [ready, pollToken, closePopup, finishLogin, pushToast, th]);

  // Handle OAuth return (?code=...&state=...) automatically inside /crm.
  useEffect(() => {
    if (!ready || oauthHandledRef.current) return;
    const params = new URLSearchParams(window.location.search);
    const code = params.get("code");
    const state = params.get("state");
    const errReason = params.get("error_description") || params.get("error");
    if (!code && !errReason) return;

    oauthHandledRef.current = true;
    const redirectURI = window.location.origin + window.location.pathname;
    window.history.replaceState({}, "", window.location.pathname + "?tab=channels");
    setSection("channels");
    onSectionChange?.("channels");

    if (errReason) {
      pushToast(errReason, "error");
      return;
    }
    if (!code || !state) return;

    setOauthWorking(true);
    void workspaceFetch("/api/v2/commercial/inbox/meta/complete", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ code, state, redirect_uri: redirectURI }),
    })
      .then(async (res) => {
        const payload = (await res.json().catch(() => ({}))) as OAuthResult;
        if (!res.ok) {
          throw new Error(payload.message || "เชื่อมต่อ Facebook ไม่สำเร็จ");
        }
        finishLogin(payload);
      })
      .catch((err: Error) => {
        pushToast(err.message, "error");
      })
      .finally(() => {
        setOauthWorking(false);
      });
  }, [ready, onSectionChange, pushToast, finishLogin]);

  const saveConfigMutation = useMutation({
    mutationFn: async () => {
      const res = await workspaceFetch("/api/v2/commercial/inbox/meta/config", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          app_id: appId.trim(),
          app_secret: appSecret.trim(),
          config_id: configId.trim(),
          page_id: pageId.trim(),
          page_access_token: pageAccessToken.trim(),
        }),
      });
      const payload = (await res.json().catch(() => ({}))) as { message?: string };
      if (!res.ok) throw new Error(payload.message || "บันทึกการตั้งค่าไม่สำเร็จ");
      return payload;
    },
    onSuccess: () => {
      setAppSecret("");
      setPageAccessToken("");
      pushToast(th ? "บันทึกการเชื่อมต่อ Meta สำเร็จ" : "Meta configuration saved", "success");
      void queryClient.invalidateQueries({ queryKey: ["commercial", "inbox", "overview"] });
    },
    onError: (err: Error) => pushToast(err.message, "error"),
  });

  const startFacebookOAuthMutation = useMutation({
    mutationFn: async () => {
      // Save non-empty credentials first so 1-click Login works seamlessly.
      if (appSecret.trim() || appId.trim() !== (overviewQuery.data?.meta.app_id ?? "") || configId.trim() !== (overviewQuery.data?.meta.config_id ?? "")) {
        const cfgRes = await workspaceFetch("/api/v2/commercial/inbox/meta/config", {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            app_id: appId.trim(),
            app_secret: appSecret.trim(),
            config_id: configId.trim(),
          }),
        });
        if (!cfgRes.ok) {
          const errBody = (await cfgRes.json().catch(() => ({}))) as { message?: string };
          throw new Error(errBody.message || "บันทึก App ID / App Secret ไม่สำเร็จ");
        }
      }
      const res = await workspaceFetch("/api/v2/commercial/inbox/meta/authorize", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          origin: window.location.origin, popup: true,
        }),
      });
      const payload = (await res.json().catch(() => ({}))) as { authorize_url?: string; poll_token?: string; message?: string };
      if (!res.ok || !payload.authorize_url || !payload.poll_token) {
        throw new Error(payload.message || "ไม่สามารถสร้างลิงก์ Facebook Login ได้");
      }
      return {url: payload.authorize_url, token: payload.poll_token};
    },
    onSuccess: ({url, token}) => {
      if (!popupRef.current || popupRef.current.closed) return;
      popupRef.current.location.href = url;
      setPollToken(token);
    },
    onError: (err: Error) => { closePopup(); pushToast(err.message, "error"); },
  });

  const selectPageMutation = useMutation({
    mutationFn: async (chosenPageId: string) => {
      const res = await workspaceFetch("/api/v2/commercial/inbox/meta/select", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ pick_token: pickToken, page_id: chosenPageId }),
      });
      const payload = (await res.json().catch(() => ({}))) as { page_name?: string; message?: string };
      if (!res.ok) throw new Error(payload.message || "ผูกเพจไม่สำเร็จ");
      return payload;
    },
    onSuccess: (payload) => {
      setPickToken(null);
      setPickPages([]);
      setSection("inbox");
      onSectionChange?.("inbox");
      pushToast(th ? `ผูกเพจ ${payload.page_name || ""} สำเร็จแล้ว` : `Bound Page ${payload.page_name || ""}`, "success");
      void queryClient.invalidateQueries({ queryKey: ["commercial", "inbox", "overview"] });
    },
    onError: (err: Error) => pushToast(err.message, "error"),
  });

  const syncMutation = useMutation({
    mutationFn: () => fetchJSON<{ synced: number; skipped_old: number }>("/api/v2/commercial/inbox/sync", {
      method: "POST", body: JSON.stringify({}),
    }),
    onSuccess: (res) => {
      pushToast(
        th
          ? `ดึงแชทใหม่ ${res.synced ?? 0} ข้อความ (ข้ามข้อความเก่ากว่า 7 วัน ${res.skipped_old ?? 0})`
          : `Synced ${res.synced ?? 0} messages (${res.skipped_old ?? 0} older than 7d skipped)`,
        "success",
      );
      void queryClient.invalidateQueries({ queryKey: ["commercial", "inbox"] });
    },
    onError: (err: Error) => {
      pushToast(err.message, "error");
      void queryClient.invalidateQueries({ queryKey: ["commercial", "inbox", "overview"] });
    },
  });

  const discardDraft = (draft: InboxDraft) => setDrafts(prev => prev.filter(d => d !== draft));
  const sendReplyMutation = useMutation({
    mutationFn: (draft: InboxDraft) => fetchJSON("/api/v2/commercial/inbox/send", {
      method: "POST",
      body: JSON.stringify({ thread_id: draft.threadId, identity_id: draft.identityId, request_id: crypto.randomUUID(), body: draft.text.trim() }),
    }),
    onSuccess: (_data, draft) => {
      discardDraft(draft);
      void queryClient.invalidateQueries({ queryKey: ["commercial", "inbox"] });
    },
    onError: () => pushToast(th ? "ส่งข้อความไม่ได้ กรุณาลองอีกครั้ง" : "Could not send the reply. Try again.", "error"),
  });

  const commandMutation = useMutation({
    mutationFn: (command: InboxCommand) => fetchJSON("/api/v2/commercial/inbox/command", {
      method: "POST", body: JSON.stringify(command),
    }),
    onSuccess: (_data, command) => {
      const refresh = queryClient.invalidateQueries({ queryKey: ["commercial", "inbox"] });
      // A successful status or assignment change makes both cached reads outdated.
      if (command.command === "update") return refresh;
    },
    onError: () => pushToast(th ? "บันทึกไม่ได้ กรุณาลองอีกครั้ง" : "Could not save changes. Try again.", "error"),
  });

  const copyValue = async (key: string, val: string | undefined) => {
    if (!val) return;
    try {
      await navigator.clipboard.writeText(val);
      setCopiedKey(key);
      setTimeout(() => setCopiedKey((prev) => (prev === key ? null : prev)), 2000);
    } catch {
      pushToast(th ? "คัดลอกไม่สำเร็จ" : "Copy failed", "error");
    }
  };

  const filteredThreads = useMemo(() => {
    const q = searchText.trim().toLowerCase();
    return threads.filter((item) => {
      if (statusFilter !== "all" && item.status !== statusFilter) return false;
      if (!q) return true;
      return (
        item.title.toLowerCase().includes(q) ||
        item.display_name?.toLowerCase().includes(q) ||
        item.last_message.toLowerCase().includes(q)
      );
    });
  }, [threads, statusFilter, searchText]);

  const meta = overviewQuery.data?.meta;
  const connected = meta?.status === "connected" && meta?.enabled;
  const thread = threadQuery.data?.thread;
  const identity = threadQuery.data?.identities[0];
  const filteredOut = selected && !filteredThreads.includes(selected);
  const updatingThread = commandMutation.isPending && commandMutation.variables.command === "update"
    && commandMutation.variables.thread_id === activeThreadId;
  const matchingTarget = selected && thread && thread.id === selected.id && visible(thread)
    && (!selected.identity_id || identity?.id === selected.identity_id) && (!identity || identity.platform === selected.platform)
    && (!selected.user_id || identity?.user_id === selected.user_id);
  const retainDetail = matchingTarget && (threadQuery.isSuccess || (threadQuery.isRefetchError && transientRefresh(threadQuery.error)));
  const visibleDetail = inboxReady && threadQuery.isSuccess && matchingTarget && !filteredOut && !updatingThread && thread.status === selected.status
    && (thread.assigned_to ?? "") === (selected.assigned_to ?? "");
  const currentDrafts = drafts.filter(d => d.target === selection && d.identityId === identity?.id);
  const reply = currentDrafts.find(d => d.kind === "reply");
  const note = currentDrafts.find(d => d.kind === "note");
  const setDraft = (kind: InboxDraft["kind"], text: string) => {
    if (!canWrite || !visibleDetail || !selection) return;
    setDrafts(prev => {
      const rest = prev.filter(d => d.threadId !== thread.id || d.kind !== kind);
      return text ? [...rest, { target: selection, threadId: thread.id, identityId: identity?.id, kind, text }] : rest;
    });
  };
  useEffect(() => {
    setDrafts(prev => prev.filter(d => {
      if (!retainInbox || !canWrite) return false;
      const row = threads.find(t => t.id === d.threadId);
      if (!row || inboxTarget(workspace, row) !== d.target) return false;
      if (d.threadId !== activeThreadId || threadQuery.isPending) return true;
      return retainDetail && d.identityId === identity?.id;
    }));
  }, [retainInbox, canWrite, workspace, threads, activeThreadId, threadQuery.isPending, retainDetail, identity?.id]);
  const lineThread = identity?.platform === "line";
  const canSend = Boolean(visibleDetail && identity?.id && (lineThread || connected));
  const sendingHere = sendReplyMutation.isPending && sendReplyMutation.variables.threadId === activeThreadId;
  const currentCallback = overviewQuery.data?.callback_urls.tailscale || `${window.location.origin}/oauth/meta/callback`;

  const handleSaveSubmit = (e: FormEvent) => {
    e.preventDefault();
    saveConfigMutation.mutate();
  };

  const handleReplySubmit = (e: FormEvent) => {
    e.preventDefault();
    if (!canWrite || !canSend || !reply?.text.trim() || sendReplyMutation.isPending) return;
    sendReplyMutation.mutate(reply);
  };

  if (!ready || overviewQuery.isPending) return <p role="status">{th ? "กำลังโหลดกล่องข้อความ…" : "Loading inbox…"}</p>;
  if (!inboxReady) return (
    <div className="cl-card cl-row" role="alert">
      {th ? "เปิดกล่องข้อความไม่ได้ กรุณาตรวจสอบสิทธิ์หรือโหลดอีกครั้ง" : "Could not open the inbox. Check your access or try again."}
      <button className="cl-btn" onClick={() => void overviewQuery.refetch()}>{th ? "ลองอีกครั้ง" : "Retry"}</button>
    </div>
  );
  if (section === "channels" && !overviewQuery.data?.can_manage) return (
    <p className="cl-card">{th ? "การเชื่อมต่อเพจจัดการโดย Owner หรือ Admin ของบริษัท" : "Only workspace owners and admins can manage Page connections."}</p>
  );

  return (
    <div className="space-y-3">
      {/* Header strip */}
      <div className="cl-card cl-row justify-between">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <span className="cl-badge whitespace-normal [overflow-wrap:anywhere]" data-testid="meta-connection-badge">
            <span
              className="cl-badge-dot shrink-0"
              style={{
                background: connected ? "var(--ok)" : meta?.status === "configured" ? "var(--warn)" : "#8c95a6",
              }}
            />
            {connected
              ? `${meta?.page_name || meta?.page_id || "Facebook Page"}${meta?.instagram_username ? ` · @${meta.instagram_username}` : ""}`
              : th
                ? "ยังไม่เชื่อมต่อ Facebook Page"
                : "Facebook Page not connected"}
          </span>
          {overviewQuery.data?.tailscale_ready && overviewQuery.data.tailscale_origin ? (
            <span className="cl-badge tabular-nums" style={{ whiteSpace: "normal", overflowWrap: "anywhere" }}>
              HTTPS: {overviewQuery.data.tailscale_origin}
            </span>
          ) : null}
        </div>

        {canWrite && <div className="cl-row">
          <details>
            <summary>{th ? "สร้างข้อความตอบกลับด่วน" : "New quick reply"}</summary>
            <form className="cl-row" onSubmit={(e) => {
              e.preventDefault();
              const form = e.currentTarget;
              const data = new FormData(form);
              commandMutation.mutate({ command: "quick_reply", title: String(data.get("title")).trim(), body: String(data.get("body")).trim() },
                { onSuccess: () => form.reset() });
            }}>
              <label>{th ? "ชื่อข้อความ" : "Quick reply title"} <input className="cl-input" name="title" required /></label>
              <label>{th ? "ข้อความตอบกลับ" : "Quick reply text"} <input className="cl-input" name="body" required /></label>
              <button className="cl-btn" disabled={commandMutation.isPending}>{th ? "บันทึกข้อความตอบกลับด่วน" : "Save quick reply"}</button>
            </form>
          </details>
          <button
            type="button"
            className="cl-btn"
            disabled={!connected || syncMutation.isPending}
            onClick={() => syncMutation.mutate()}
          >
            <RefreshCw size={14} className={syncMutation.isPending ? "animate-spin" : ""} />
            {th ? "ดึงแชทจากเพจ" : "Sync Chats"}
          </button>
        </div>}
      </div>

      {section === "channels" ? (
        <div className="space-y-3">
          {pickPages.length > 0 && pickToken ? (
            <div className="cl-card space-y-3" data-testid="meta-page-picker">
              <strong className="block text-sm">
                {th ? "เลือก Facebook Page ที่ต้องการผูกกับ obserp" : "Choose a Facebook Page to bind"}
              </strong>
              <p className="cl-page-sub text-xs">
                {th
                  ? "บัญชี Facebook นี้ดูแลหลายเพจ กดเลือกเพจที่ต้องการเปิดรับแชทและคอมเมนต์"
                  : "Multiple Pages found for this Facebook login. Select the Page to connect."}
              </p>
              <div className="cl-grid">
                {pickPages.map((p) => (
                  <button
                    key={p.id}
                    type="button"
                    className="cl-card text-left hover:border-[var(--ring)]"
                    disabled={selectPageMutation.isPending}
                    onClick={() => selectPageMutation.mutate(p.id)}
                  >
                    <strong className="block text-sm">{p.name}</strong>
                    <span className="cl-page-sub text-xs tabular-nums">Page ID: {p.id}</span>
                    {p.instagram_username ? (
                      <span className="cl-badge mt-2">IG: @{p.instagram_username}</span>
                    ) : null}
                  </button>
                ))}
              </div>
            </div>
          ) : null}

          <div className="cl-card space-y-3" data-testid="meta-connect-card">
            <div className="cl-page-head">
              <div>
                <strong className="flex items-center gap-2 text-sm">
                  <Link2 size={15} />
                  {th ? "เชื่อมต่อ Facebook Page และ Instagram DM" : "Connect Facebook Page & IG DM"}
                </strong>
                <p className="cl-page-sub text-xs">
                  {th
                    ? "ทำงานบนเซิร์ฟเวอร์ Go ในเครื่อง 100% — ใช้ URL ด้านล่างเพื่อตั้งค่า OAuth ใน Meta Test App"
                    : "Runs 100% in local Go obserpd. Add the Redirect URI below to your Meta Test App."}
                </p>
              </div>
            </div>

            {/* Safety Notice + Redirect URI */}
            <div className="cl-card space-y-2" style={{ background: "var(--card-alt)" }}>
              <div className="flex items-center gap-2 text-xs font-semibold">
                <ShieldAlert size={14} />
                <span>
                  {th
                    ? "Valid OAuth Redirect URI ที่ต้องใส่ใน Meta App (Test App แนะนำ: BoomBigNose Chat 1109462245209840):"
                    : "Valid OAuth Redirect URI to whitelist in Meta App Settings:"}
                </span>
              </div>
              <div className="cl-row">
                <code className="text-xs px-2 py-1 rounded border border-[var(--border)] bg-[var(--card)] tabular-nums break-all">
                  {currentCallback}
                </code>
                <button
                  type="button"
                  className="cl-btn"
                  onClick={() => void copyValue("current_cb", currentCallback)}
                >
                  {copiedKey === "current_cb" ? <Check size={13} /> : <Copy size={13} />}
                  <span>{th ? "คัดลอก URL นี้" : "Copy URI"}</span>
                </button>
                {overviewQuery.data?.callback_urls.local &&
                overviewQuery.data.callback_urls.local !== currentCallback ? (
                  <button
                    type="button"
                    className="cl-btn whitespace-normal text-left break-all"
                    onClick={() => void copyValue("local_cb", overviewQuery.data?.callback_urls.local)}
                  >
                    {copiedKey === "local_cb" ? <Check size={13} className="shrink-0" /> : <Copy size={13} className="shrink-0" />}
                    <span className="tabular-nums">{overviewQuery.data.callback_urls.local}</span>
                  </button>
                ) : null}
              </div>
            </div>

            <form className="space-y-3" onSubmit={handleSaveSubmit}>
              <div className="cl-grid">
                <div className="space-y-1">
                  <label htmlFor="meta-app-id" className="cl-kpi-label">
                    Meta App ID
                  </label>
                  <input
                    id="meta-app-id"
                    className="cl-input w-full tabular-nums"
                    placeholder="1109462245209840"
                    value={appId}
                    onChange={(e) => setAppId(e.target.value)}
                  />
                </div>
                <div className="space-y-1">
                  <label htmlFor="meta-app-secret" className="cl-kpi-label">
                    App Secret {meta?.has_app_secret ? (th ? "(บันทึกแล้ว — เว้นว่างหากไม่เปลี่ยน)" : "(saved)") : ""}
                  </label>
                  <input
                    id="meta-app-secret"
                    type="password"
                    autoComplete="off"
                    className="cl-input w-full"
                    placeholder={meta?.has_app_secret ? "••••••••••••" : th ? "ใส่ Meta App Secret" : "Paste App Secret"}
                    value={appSecret}
                    onChange={(e) => setAppSecret(e.target.value)}
                  />
                </div>
                <div className="space-y-1">
                  <label htmlFor="meta-config-id" className="cl-kpi-label">
                    Login for Business Config ID {th ? "(ถ้ามี)" : "(optional)"}
                  </label>
                  <input
                    id="meta-config-id"
                    className="cl-input w-full tabular-nums"
                    placeholder="2550135045508257"
                    value={configId}
                    onChange={(e) => setConfigId(e.target.value)}
                  />
                </div>
              </div>

              <div className="cl-row">
                <button
                  type="button"
                  className="cl-btn cl-btn-primary whitespace-normal text-left"
                  data-testid="facebook-login-btn"
                  disabled={oauthWorking || startFacebookOAuthMutation.isPending}
                  onClick={() => {
                    if (pollToken) { closePopup(); setPollToken(""); return; }
                    const popup = window.open("/oauth/meta/wait", "_blank", "popup,width=540,height=700");
                    if (!popup) {
                      pushToast(th ? "กรุณาอนุญาตหน้าต่างป๊อปอัปแล้วลองอีกครั้ง" : "Allow popups and try again.", "error");
                      return;
                    }
                    popup.opener = null;
                    popupRef.current = popup;
                    startFacebookOAuthMutation.mutate();
                  }}
                >
                  {pollToken ? (th ? "ยกเลิกการรอ Facebook" : "Cancel Facebook login") : oauthWorking || startFacebookOAuthMutation.isPending
                    ? th
                      ? "กำลังเชื่อมต่อ Facebook..."
                      : "Connecting..."
                    : th
                      ? "เชื่อมต่อด้วย Facebook (Login & เลือกเพจ)"
                      : "Connect with Facebook"}
                </button>
                <button
                  type="submit"
                  className="cl-btn"
                  disabled={saveConfigMutation.isPending}
                >
                  {th ? "บันทึกการตั้งค่า" : "Save Config"}
                </button>
                <button
                  type="button"
                  className="cl-btn whitespace-normal text-left"
                  onClick={() => setDirectOpen((prev) => !prev)}
                >
                  {directOpen
                    ? th
                      ? "ซ่อนโหมดกรอก Page Token ตรง"
                      : "Hide Direct Token"
                    : th
                      ? "หรือผูกด่วนด้วย Page Access Token"
                      : "Or bind directly with Page Token"}
                </button>
              </div>

              {directOpen ? (
                <div className="cl-card space-y-2" style={{ background: "var(--card-alt)" }}>
                  <div className="cl-grid">
                    <div className="space-y-1">
                      <label htmlFor="meta-page-id" className="cl-kpi-label">
                        Facebook Page ID
                      </label>
                      <input
                        id="meta-page-id"
                        className="cl-input w-full tabular-nums"
                        placeholder="ตัวเลข Page ID"
                        value={pageId}
                        onChange={(e) => setPageId(e.target.value)}
                      />
                    </div>
                    <div className="space-y-1">
                      <label htmlFor="meta-page-token" className="cl-kpi-label">
                        Page Access Token {meta?.has_page_token ? "(saved)" : ""}
                      </label>
                      <input
                        id="meta-page-token"
                        type="password"
                        autoComplete="off"
                        className="cl-input w-full"
                        placeholder="EAA..."
                        value={pageAccessToken}
                        onChange={(e) => setPageAccessToken(e.target.value)}
                      />
                    </div>
                  </div>
                  <button type="submit" className="cl-btn cl-btn-primary" disabled={saveConfigMutation.isPending}>
                    {th ? "ทดสอบโทเคนและผูกเพจทันที" : "Verify Token & Bind Page"}
                  </button>
                </div>
              ) : null}
            </form>
          </div>
        </div>
      ) : (
        <div className="grid gap-3 cl-inbox-grid">
          {/* Thread list */}
          <div className="cl-card space-y-2">
            <input
              type="search"
              className="cl-input w-full"
              aria-label={th ? "ค้นหาแชท" : "Search chats"}
              placeholder={th ? "ค้นหาชื่อลูกค้าหรือข้อความ..." : "Search chats..."}
              value={searchText}
              onChange={(e) => setSearchText(e.target.value)}
            />
            <select
              className="cl-input w-full"
              aria-label={th ? "สถานะแชท" : "Chat status"}
              data-testid="crm-status-filter"
              value={statusFilter}
              onChange={(e) => setStatusFilter(e.target.value as typeof statusFilter)}
            >
              {(["all", "open", "pending", "closed"] as const).map((st) => (
                <option key={st} value={st}>
                  {st === "all" ? (th ? "ทุกสถานะ" : "All statuses") : valueLabel(st, th ? "th" : "en")}
                </option>
              ))}
            </select>
            <div className="space-y-1 max-h-[min(68dvh,720px)] overflow-y-auto">
              {filteredThreads.length === 0 ? (
                <p className="cl-page-sub text-xs py-4">
                  {th ? "ไม่มีแชทที่ตรงกับตัวกรอง" : "No matching conversations."}
                </p>
              ) : (
                filteredThreads.map((item) => (
                  <button
                    key={item.id}
                    type="button"
                    className={`cl-card w-full text-left space-y-1 ${
                      item.id === activeThreadId ? "border-[var(--ring)]" : ""
                    }`}
                    style={{ padding: "10px 12px" }}
                    aria-pressed={item.id === activeThreadId}
                    onClick={() => setSelection(inboxTarget(workspace, item))}
                  >
                    <div className="flex items-center justify-between gap-2 text-xs">
                      <strong className="truncate leading-normal text-sm">
                        {item.display_name || item.title}
                      </strong>
                      <span className="cl-badge uppercase shrink-0">{item.platform}</span>
                    </div>
                    <div className="flex items-center justify-between gap-2 text-xs text-[var(--muted-ink)]">
                      <span className="truncate leading-normal">{item.last_message || "..."}</span>
                      {item.unread ? <span className="cl-badge-dot shrink-0" /> : null}
                    </div>
                  </button>
                ))
              )}
            </div>
          </div>

          {/* Conversation view */}
          <div className="cl-card flex flex-col justify-between space-y-3 min-h-[min(68dvh,720px)] max-h-[min(78dvh,820px)]">
            {filteredOut ? (
              <div className="space-y-2">
                <p role="status">{th ? "แชทที่เลือกไม่ตรงกับตัวกรอง" : "The selected conversation doesn’t match the filters."}</p>
                <button type="button" className="cl-btn" onClick={() => { setStatusFilter("all"); setSearchText(""); }}>
                  {th ? "ล้างตัวกรอง" : "Clear filters"}
                </button>
              </div>
            ) : selected && threadQuery.isPending ? (
              <p role="status">{th ? "กำลังโหลดแชท…" : "Loading conversation…"}</p>
            ) : selected && !visibleDetail && (updatingThread || overviewQuery.isFetching || threadQuery.isFetching) ? (
              <p role="status">{th ? "กำลังอัปเดตแชท…" : "Updating conversation…"}</p>
            ) : selected && !visibleDetail ? (
              <p role="alert">{th ? "เปิดแชทนี้ไม่ได้ กรุณาเลือกแชทอื่น" : "This conversation is unavailable. Select another conversation."}</p>
            ) : visibleDetail && threadQuery.data ? (
              <>
                <div className="cl-page-head border-b border-[var(--border)] pb-2">
                  <div>
                    <strong className="text-sm">{threadQuery.data.thread.title}</strong>
                    <div className="cl-page-sub text-xs">
                      {threadQuery.data.identities[0]?.platform.toUpperCase()} ·{" "}
                      <span className="tabular-nums">{threadQuery.data.identities[0]?.user_id}</span>
                    </div>
                  </div>
                  {selected.unread && <MarkInboxRead key={thread.id} threadId={thread.id} />}
                  {canWrite ? <select
                    aria-label={th ? "สถานะแชท" : "Thread status"}
                    className="cl-input text-xs"
                    value={threadQuery.data.thread.status}
                    disabled={commandMutation.isPending}
                    onChange={(e) => commandMutation.mutate({ command: "update", thread_id: thread.id, status: e.target.value })}
                  >
                    {(["open", "pending", "closed"] as const).map((st) => (
                      <option key={st} value={st}>{valueLabel(st, th ? "th" : "en")}</option>
                    ))}
                  </select> : <span className="cl-badge">{valueLabel(thread.status, th ? "th" : "en")}</span>}
                  {canWrite && canManageTeam && <form key={`assign-${thread.id}-${thread.assigned_to ?? ""}`} className="cl-row" onSubmit={(e) => {
                    e.preventDefault();
                    const assigned = String(new FormData(e.currentTarget).get("assignee") ?? "").trim();
                    commandMutation.mutate({ command: "update", thread_id: thread.id, status: thread.status, assigned_to: assigned });
                  }}>
                    <label>{th ? "รหัสผู้รับผิดชอบ (เว้นว่างเพื่อคืนคิว)" : "Assignee ID (leave blank to return to queue)"}
                      <input name="assignee" list="inbox-assignees" className="cl-input" defaultValue={thread.assigned_to ?? ""} />
                    </label>
                    <datalist id="inbox-assignees">
                      {[...new Set([userId, ...threads.map((item) => item.assigned_to)])].map((id) => id && <option key={id} value={id} />)}
                    </datalist>
                    <button className="cl-btn" disabled={commandMutation.isPending}>{th ? "มอบหมาย" : "Assign"}</button>
                  </form>}
                  {canWrite && !canManageTeam && !thread.assigned_to && userId && <button
                    type="button" className="cl-btn" disabled={commandMutation.isPending}
                    onClick={() => commandMutation.mutate({ command: "update", thread_id: thread.id, status: thread.status, assigned_to: userId })}
                  >{th ? "รับแชทนี้" : "Claim thread"}</button>}
                </div>

                <div className="flex-1 min-h-0 space-y-2 overflow-y-auto py-1">
                  {threadQuery.data.messages.map((m) => (
                    <div
                      key={m.id}
                      className={`flex ${m.direction === "out" ? "justify-end" : "justify-start"}`}
                    >
                      <div
                        className="cl-card max-w-[min(78%,72ch)] space-y-1"
                        style={{
                          padding: "8px 12px",
                          background: m.direction === "out" ? "var(--sidebar)" : "var(--card-alt)",
                        }}
                      >
                        <div className="text-sm whitespace-pre-wrap break-words">{m.body}</div>
                        <div className="text-xs text-[var(--muted-ink)] tabular-nums">
                          {new Date(m.happened_at).toLocaleString()} · {m.delivery}
                        </div>
                      </div>
                    </div>
                  ))}
                </div>

                <div className="space-y-2 border-t border-[var(--border)] pt-2">
                  {canWrite && <>
                    {(overviewQuery.data?.quick_replies ?? []).length > 0 && <select
                      aria-label={th ? "ใช้ข้อความตอบกลับด่วน" : "Use quick reply"} value="" className="cl-input"
                      onChange={(e) => setDraft("reply", e.target.value)} disabled={!canSend || sendingHere}
                    >
                      <option value="">{th ? "เลือกข้อความตอบกลับด่วน" : "Select quick reply"}</option>
                      {overviewQuery.data?.quick_replies.map((item) => <option key={item.id} value={item.body}>{item.title}</option>)}
                    </select>}
                    <form className="cl-row" onSubmit={handleReplySubmit}>
                      <input
                        className="cl-input flex-1"
                        placeholder={
                          lineThread ? (th ? "พิมพ์ข้อความตอบกลับผ่าน LINE..." : "Reply via LINE...")
                          : canSend
                            ? th
                              ? "พิมพ์ข้อความตอบกลับลูกค้า (ส่งผ่าน Meta Graph API)..."
                              : "Reply via Meta Graph API..."
                            : th
                              ? "เชื่อมต่อเพจก่อนตอบกลับ"
                              : "Connect Page before sending"
                        }
                        value={reply?.text ?? ""}
                        disabled={!canSend || sendingHere}
                        onChange={(e) => setDraft("reply", e.target.value)}
                      />
                      <button
                        type="submit"
                        className="cl-btn cl-btn-primary"
                        disabled={!canSend || !reply?.text.trim() || sendReplyMutation.isPending}
                      >
                        <Send size={14} />
                        {th ? "ส่ง" : "Send"}
                      </button>
                    </form>

                    <div className="cl-row">
                      <input
                        className="cl-input flex-1 text-xs"
                        placeholder={th ? "บันทึกโน้ตภายในทีม (ลูกค้าไม่เห็น)..." : "Internal team note..."}
                        value={note?.text ?? ""}
                        onChange={(e) => setDraft("note", e.target.value)}
                      />
                      <button
                        type="button"
                        className="cl-btn text-xs"
                        disabled={!note?.text.trim() || commandMutation.isPending}
                        onClick={() => {
                          if (!note?.text.trim() || commandMutation.isPending) return;
                          commandMutation.mutate({ command: "note", thread_id: thread.id, body: note.text.trim() },
                            { onSuccess: () => discardDraft(note) });
                        }}
                      >
                        {th ? "บันทึกโน้ต" : "Save Note"}
                      </button>
                    </div>
                  </>}
                  {threadQuery.data.notes.length > 0 ? (
                    <div className="flex flex-wrap gap-1">
                      {threadQuery.data.notes.slice(0, 3).map((n) => (
                        <span key={n.id} className="cl-badge text-xs whitespace-normal [overflow-wrap:anywhere]">
                          {th ? "โน้ต" : "Note"}: {n.body}
                        </span>
                      ))}
                    </div>
                  ) : null}
                </div>
              </>
            ) : (
              <div className="flex flex-col items-center justify-center flex-1 text-center space-y-2">
                <MessageSquare size={28} />
                <strong className="text-sm">
                  {th ? "เลือกแชทเพื่อดูประวัติ" : "Select a conversation to view its history."}
                </strong>
                {/* The เชื่อม Facebook / เพจ tab is right above; no second button for it. */}
                {!connected && overviewQuery.data?.can_manage ? (
                  <p className="cl-page-sub text-xs">
                    {th ? "ยังไม่ได้เชื่อมเพจ เปิดแท็บ เชื่อม Facebook / เพจ ด้านบน" : "No Page connected yet: open the Facebook / Pages tab above."}
                  </p>
                ) : null}
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
