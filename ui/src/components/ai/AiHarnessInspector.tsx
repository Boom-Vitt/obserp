import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  Brain,
  Database,
  ExternalLink,
  Plus,
  Search,
  ShieldCheck,
  Trash2,
  Wrench,
} from "lucide-react";
import { useState, type FormEvent } from "react";
import {
  fetchAiApprovals,
  fetchAiHarnessMemories,
  fetchAiHarnessStatus,
  forgetAiHarnessMemory,
  rememberAiHarnessMemory,
  searchAiHarnessRag,
  type MemoryTier,
} from "../../lib/erpSuiteApi";
import { useI18n } from "../../lib/i18n";
import { useAccess, useAuthSession } from "../AuthGate";
import { useToast } from "../ToastProvider";
import {
  AiApprovalQueue,
  ApprovalCard,
  canDecideApproval,
  canSeeTechnicalApprovalDetails,
  formatApprovalSentence,
} from "./ApprovalCard";

export {
  AiApprovalQueue,
  ApprovalCard,
  canDecideApproval,
  canSeeTechnicalApprovalDetails,
  formatApprovalSentence,
};

export type HarnessTab = "rag" | "approvals" | "memory";

export function AiHarnessInspector({
  compact = false,
  initialTab = "rag",
  onNavigate,
}: {
  compact?: boolean;
  initialTab?: HarnessTab;
  onNavigate?: (href: string) => void;
}) {
  const { locale } = useI18n();
  const th = locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const { ready, session } = useAuthSession();
  const access = useAccess();
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const showTechnical = canSeeTechnicalApprovalDetails(access, session);

  // The AI-only (harness) server blocks approvals: no query, tab, panel or badge.
  const harness = access.harness;
  const [subTab, setSubTab] = useState<HarnessTab>(harness && initialTab === "approvals" ? "rag" : initialTab);
  const [ragInput, setRagInput] = useState("");
  const [ragQuery, setRagQuery] = useState("FEFO");

  const [memSearch, setMemSearch] = useState("");
  const [memTier, setMemTier] = useState<"all" | MemoryTier>("all");
  const [showHistory, setShowHistory] = useState(true);
  const [newTier, setNewTier] = useState<MemoryTier>("semantic");
  const [newSubject, setNewSubject] = useState("");
  const [newContent, setNewContent] = useState("");
  const [memError, setMemError] = useState<string | null>(null);

  const statusQuery = useQuery({
    queryKey: ["ai-harness", "status"],
    queryFn: fetchAiHarnessStatus,
    enabled: ready,
    staleTime: 15_000,
    retry: false,
  });

  const approvalsQuery = useQuery({
    queryKey: ["ai-harness", "approvals"],
    queryFn: fetchAiApprovals,
    enabled: ready && !harness,
    staleTime: 10_000,
    retry: false,
  });

  const ragSearchQuery = useQuery({
    queryKey: ["ai-harness", "rag", ragQuery],
    queryFn: () => searchAiHarnessRag(ragQuery, 8),
    enabled: ready && ragQuery.trim().length > 0,
    staleTime: 10_000,
    retry: false,
  });

  const memoriesQuery = useQuery({
    queryKey: ["ai-harness", "memories", memSearch, memTier, showHistory, ...(session?.operating_site ? [session.operating_site] : [])],
    queryFn: () => fetchAiHarnessMemories(memSearch, memTier, showHistory),
    enabled: ready,
    staleTime: 10_000,
    retry: false,
  });

  const rememberMutation = useMutation({
    mutationFn: () => rememberAiHarnessMemory({ content: newContent, tier: newTier, subject: newSubject }),
    onSuccess: () => {
      setNewContent("");
      setNewSubject("");
      setMemError(null);
      pushToast(tx("บันทึกความจำแบบ Bi-Temporal แล้ว", "Saved to tiered bi-temporal memory"), "success");
      void queryClient.invalidateQueries({ queryKey: ["ai-harness", "memories"] });
    },
    onError: (err) => {
      setMemError(err instanceof Error ? err.message : String(err));
    },
  });

  const forgetMutation = useMutation({
    mutationFn: (id: string) => forgetAiHarnessMemory(id),
    onError: () => pushToast(tx("ลบความจำไม่สำเร็จ ลองอีกครั้ง", "Could not delete memory. Try again."), "error"),
    onSuccess: () => {
      pushToast(tx("ลบความจำแล้ว", "Memory forgotten"), "success");
      void queryClient.invalidateQueries({ queryKey: ["ai-harness", "memories"] });
    },
  });

  // No figure shows until its call has answered: a failed or pending call is never shown as a default value.
  const statusData = statusQuery.data?.data;
  const approvals = approvalsQuery.data?.data?.items;
  const pendingCount = approvals
    ? approvals.filter((a) => a.status === "PENDING_APPROVAL").length || statusData?.pending_approvals || 0
    : null;
  const harnessError = statusQuery.error ?? (harness ? null : approvalsQuery.error);
  const ragRes = ragSearchQuery.data?.data;
  const memories = memoriesQuery.data?.data?.items ?? [];
  const errorText = (err: unknown) => (err instanceof Error ? err.message : String(err));

  const handleRagSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (!ragInput.trim()) return;
    setRagQuery(ragInput.trim());
  };

  const handleRememberSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (!newContent.trim()) return;
    rememberMutation.mutate();
  };

  return (
    <section
      className={`cl-card space-y-3${compact ? " p-3" : ""}`}
      aria-label={tx("ตรวจสอบ AI Harness", "AI Harness Inspector")}
      data-testid="ai-harness-inspector"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="cl-brand-mark text-sm font-bold">
          <ShieldCheck size={16} aria-hidden />
          <span>{tx("Frontier AI Harness (RAG · Maker-Checker · Memory)", "Frontier AI Harness Inspector")}</span>
        </div>
        <div className="flex flex-wrap items-center gap-1.5 text-xs">
          <span className="cl-badge" data-testid="harness-non-samd-badge">
            Non-SaMD · Zero-PHI
          </span>
          {statusData ? (
            <>
              <span className="cl-badge tabular-nums">
                CaMeL: {statusData.camel_enabled === false ? "OFF" : "ACTIVE"}
              </span>
              <span className="cl-badge tabular-nums">
                RRF k={statusData.rrf_k}
              </span>
            </>
          ) : null}
          {pendingCount !== null && !harness ? (
            <span className="cl-badge tabular-nums" data-testid="harness-pending-count">
              {tx(`รออนุมัติ ${pendingCount}`, `${pendingCount} Pending`)}
            </span>
          ) : null}
          {!harnessError && !statusData ? (
            <span className="cl-badge" data-testid="harness-loading">
              {tx("กำลังโหลด…", "Loading…")}
            </span>
          ) : null}
        </div>
      </div>

      {harnessError ? (
        <div className="cl-auth-alert text-xs" role="alert" data-testid="harness-error">
          <AlertTriangle size={14} className="mr-1 inline" aria-hidden />
          {tx("โหลดสถานะ AI ไม่สำเร็จ", "Could not load the AI status")}: {errorText(harnessError)}
        </div>
      ) : null}

      <div className="cl-ai-tabs" role="tablist" aria-label={tx("แท็บ AI Harness", "AI Harness Tabs")}>
        <button
          type="button"
          role="tab"
          aria-selected={subTab === "rag"}
          className={`cl-btn text-xs${subTab === "rag" ? " cl-btn-primary" : ""}`}
          data-testid="harness-tab-rag"
          onClick={() => setSubTab("rag")}
        >
          <Database size={13} aria-hidden />
          {tx("RAG & JCI SOP", "Hybrid RAG")}
        </button>
        {harness ? null : (
          <button
            type="button"
            role="tab"
            aria-selected={subTab === "approvals"}
            className={`cl-btn text-xs${subTab === "approvals" ? " cl-btn-primary" : ""}`}
            data-testid="harness-tab-approvals"
            onClick={() => setSubTab("approvals")}
          >
            <Wrench size={13} aria-hidden />
            {pendingCount === null
              ? tx("เครื่องมือ & อนุมัติ", "Tools & Approvals")
              : tx(`เครื่องมือ & อนุมัติ (${pendingCount})`, `Tools & Approvals (${pendingCount})`)}
          </button>
        )}
        <button
          type="button"
          role="tab"
          aria-selected={subTab === "memory"}
          className={`cl-btn text-xs${subTab === "memory" ? " cl-btn-primary" : ""}`}
          data-testid="harness-tab-memory"
          onClick={() => setSubTab("memory")}
        >
          <Brain size={13} aria-hidden />
          {tx("ความจำ Bi-Temporal", "Tiered Memory")}
        </button>
      </div>

      {subTab === "rag" ? (
        <div className="space-y-3" data-testid="harness-pane-rag">
          <form onSubmit={handleRagSubmit} className="cl-row">
            <input
              type="search"
              className="cl-input flex-1"
              value={ragInput}
              onChange={(e) => setRagInput(e.target.value)}
              placeholder={tx("ค้นหา JCI 8th Ed. SOPs, FEFO, 3-Way Match, SSO 2026...", "Search JCI 8th Ed. SOPs, FEFO, 3-Way Match, SSO 2026...")}
              data-testid="harness-rag-input"
            />
            <button type="submit" className="cl-btn cl-btn-primary" data-testid="harness-rag-submit">
              <Search size={14} aria-hidden />
              {tx("ค้นหา", "Search")}
            </button>
          </form>

          <div className="flex flex-wrap gap-1.5 text-xs">
            {[
              { q: "FEFO", label: "JCI FEFO" },
              { q: "3-Way", label: "3-Way Match" },
              { q: "SSO", label: "SSO 2026" },
              { q: "SQE", label: "JCI SQE" },
              { q: "diagnose antibiotic dosage", label: tx("ทดสอบ Non-SaMD", "Test Non-SaMD") },
            ].map((chip) => (
              <button
                key={chip.q}
                type="button"
                className="cl-btn text-xs"
                onClick={() => {
                  setRagInput(chip.q);
                  setRagQuery(chip.q);
                }}
              >
                {chip.label}
              </button>
            ))}
          </div>

          {ragSearchQuery.isError ? (
            <div className="cl-auth-alert text-xs" role="alert" data-testid="harness-rag-error">
              {errorText(ragSearchQuery.error)}
            </div>
          ) : null}

          {ragRes && (ragRes.status === "refused_clinical" || ragRes.status === "refused_sensitive_data") ? (
            <div className="cl-auth-alert text-xs" role="alert" data-testid="harness-rag-refusal">
              <AlertTriangle size={14} className="mr-1 inline" aria-hidden />
              {ragRes.message}
            </div>
          ) : null}

          <div className="space-y-2">
            {(ragRes?.hits ?? []).map((hit) => (
              <article
                key={hit.id}
                className="rounded-lg border border-[var(--border)] bg-[var(--stage)] p-3 text-xs space-y-1.5"
                data-testid="harness-rag-hit"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="cl-badge">{hit.citation_id}</span>
                    <span className="cl-badge">{hit.section}</span>
                    {hit.grounded ? <span className="cl-badge">Grounded</span> : null}
                  </div>
                  <span className="tabular-nums text-[var(--muted-ink)]">RRF {hit.score.toFixed(4)}</span>
                </div>
                <strong className="block text-sm">{hit.title}</strong>
                <p className="m-0 text-[var(--muted-ink)]">{hit.content}</p>
                <a
                  href={hit.href}
                  className="cl-btn text-xs"
                  onClick={(e) => {
                    if (onNavigate) {
                      e.preventDefault();
                      onNavigate(hit.href);
                    }
                  }}
                >
                  <ExternalLink size={12} aria-hidden />
                  {tx(`เปิด ${hit.href}`, `Open ${hit.href}`)}
                </a>
              </article>
            ))}
          </div>
        </div>
      ) : null}

      {subTab === "approvals" ? (
        <div className="space-y-3">
          <AiApprovalQueue />

          {showTechnical && statusData ? (
            <details className="rounded-lg border border-[var(--border)] bg-[var(--stage)] p-3 text-xs">
              <summary className="cursor-pointer font-semibold">
                {tx(
                  `เครื่องมือ ERP ที่เปิดใช้งาน CaMeL (${(statusData.tools ?? []).length} รายการ)`,
                  `Active CaMeL-Guarded Tools (${(statusData.tools ?? []).length})`,
                )}
              </summary>
              <div className="mt-2 grid gap-1.5 sm:grid-cols-2">
                {(statusData.tools ?? []).map((tl) => (
                  <div key={tl.name} className="rounded border border-[var(--border)] bg-[var(--card)] p-2">
                    <div className="flex items-center justify-between gap-1">
                      <strong className="font-mono">{tl.name}</strong>
                      <span className="cl-badge">{tl.capability}</span>
                    </div>
                    <p className="m-0 mt-1 text-xs text-[var(--muted-ink)]">{tl.description}</p>
                  </div>
                ))}
              </div>
            </details>
          ) : null}
        </div>
      ) : null}

      {subTab === "memory" ? (
        <div className="space-y-3" data-testid="harness-pane-memory">
          <form onSubmit={handleRememberSubmit} className="space-y-2">
            <div className="cl-row">
              <select
                className="cl-input text-xs"
                value={newTier}
                onChange={(e) => setNewTier(e.target.value as MemoryTier)}
                aria-label={tx("ระดับความจำ", "Memory Tier")}
                data-testid="harness-memory-tier"
              >
                <option value="semantic">Semantic (Facts)</option>
                <option value="episodic">Episodic (Preferences)</option>
                <option value="procedural">Procedural (Policy)</option>
              </select>
              <input
                type="text"
                className="cl-input text-xs"
                value={newSubject}
                onChange={(e) => setNewSubject(e.target.value)}
                placeholder={tx("คีย์หัวข้อ (ไม่บังคับ)", "Subject key (optional)")}
                data-testid="harness-memory-subject"
              />
            </div>
            <div className="cl-row">
              <input
                type="text"
                className="cl-input flex-1"
                value={newContent}
                onChange={(e) => setNewContent(e.target.value)}
                placeholder={tx("จดจำข้อเท็จจริงใหม่ (สแกน PII/Secret อัตโนมัติ)...", "Remember fact or policy (auto PII/secret scrubbed)...")}
                data-testid="harness-memory-input"
              />
              <button
                type="submit"
                className="cl-btn cl-btn-primary"
                disabled={rememberMutation.isPending || !newContent.trim()}
                data-testid="harness-remember-btn"
              >
                <Plus size={14} aria-hidden />
                {tx("จำไว้", "Remember")}
              </button>
            </div>
          </form>

          {memError ? (
            <div className="cl-auth-alert text-xs" role="alert" data-testid="harness-memory-error">
              {memError}
            </div>
          ) : null}

          <div className="cl-row text-xs">
            <input
              type="search"
              className="cl-input flex-1"
              value={memSearch}
              onChange={(e) => setMemSearch(e.target.value)}
              placeholder={tx("กรองความจำ...", "Filter memories...")}
            />
            <select
              className="cl-input text-xs"
              value={memTier}
              onChange={(e) => setMemTier(e.target.value as "all" | MemoryTier)}
              aria-label="Filter tier"
            >
              <option value="all">{tx("ทุกชั้น", "All tiers")}</option>
              <option value="semantic">Semantic</option>
              <option value="episodic">Episodic</option>
              <option value="procedural">Procedural</option>
            </select>
            <label className="cl-row cursor-pointer" style={{ gap: 4 }}>
              <input type="checkbox" checked={showHistory} onChange={(e) => setShowHistory(e.target.checked)} />
              <span>{tx("แสดงประวัติ Bi-Temporal", "History")}</span>
            </label>
          </div>

          {memoriesQuery.isError ? (
            <div className="cl-auth-alert text-xs" role="alert" data-testid="harness-memories-error">
              {errorText(memoriesQuery.error)}
            </div>
          ) : null}

          <div className="space-y-2">
            {memories.map((m) => (
              <div
                key={m.id}
                className={`rounded-lg border border-[var(--border)] bg-[var(--stage)] p-2.5 text-xs space-y-1${
                  m.valid_to ? " opacity-75" : ""
                }`}
                data-testid="harness-memory-item"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="cl-badge">{m.tier}</span>
                    {session?.operating_site && <span className="cl-badge">{tx("สาขา", "Site")} {session.operating_site}</span>}
                    {m.subject ? <span className="cl-badge font-mono">{m.subject}</span> : null}
                    {m.valid_to ? <span className="cl-badge">Superseded</span> : <span className="cl-badge">Active</span>}
                  </div>
                  <button
                    type="button"
                    className="cl-btn text-xs"
                    aria-label={`Forget ${m.id}`}
                    data-testid={`harness-forget-${m.id}`}
                    disabled={forgetMutation.isPending}
                    onClick={() => forgetMutation.mutate(m.id)}
                  >
                    <Trash2 size={12} aria-hidden />
                    {tx("ลืม", "Forget")}
                  </button>
                </div>
                <p className="m-0">{m.content}</p>
                <div className="tabular-nums text-xs text-[var(--muted-ink)]">
                  valid_from: {m.valid_from}
                  {m.valid_to ? ` → valid_to: ${m.valid_to}` : ""}
                  {m.superseded_by ? ` (superseded_by ${m.superseded_by})` : ""}
                </div>
              </div>
            ))}
          </div>
        </div>
      ) : null}
    </section>
  );
}
