import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import {
  CheckCircle2,
  Download,
  Lock,
  RefreshCw,
  Share2,
  ShieldCheck,
  ThumbsDown,
  XCircle,
} from "lucide-react";
import { useAuthSession } from "../AuthGate";
import { useToast } from "../ToastProvider";
import { MetricStrip, type MetricItem } from "../ui/MetricStrip";
import { useI18n } from "../../lib/i18n";
import { botsQueryKey, listBots } from "../../lib/aiBotsApi";
import {
  benchmarkApiErrorText,
  forbidden,
  exportIngestDataset,
  listIngestItems,
  patchIngestItem,
  type ExportIngestResponse,
  type IngestItem,
  type IngestStatus,
} from "../../lib/botBenchmarkApi";

const STATUS_FILTERS: readonly { value: "" | IngestStatus; th: string; en: string }[] = [
  { value: "", th: "ทุกสถานะ", en: "All statuses" },
  { value: "staging", th: "รอตรวจ", en: "Staging" },
  { value: "correction_needed", th: "ต้องแก้ไข", en: "Correction needed" },
  { value: "approved", th: "อนุมัติแล้ว", en: "Approved" },
  { value: "rejected", th: "คัดออก", en: "Rejected" },
];

function statusToneStyle(status: IngestStatus): { fg: string; bg: string; labelTh: string; labelEn: string } {
  switch (status) {
    case "approved":
      return { fg: "var(--tone-positive)", bg: "var(--tone-positive-bg)", labelTh: "อนุมัติแล้ว", labelEn: "Approved" };
    case "correction_needed":
      return { fg: "var(--tone-danger)", bg: "var(--tone-danger-bg)", labelTh: "ต้องแก้ไข (ไม่ถูกใจ)", labelEn: "Correction needed" };
    case "rejected":
      return { fg: "var(--tone-warning)", bg: "var(--tone-warning-bg)", labelTh: "คัดออก", labelEn: "Rejected" };
    default:
      return { fg: "var(--tone-info)", bg: "var(--tone-info-bg)", labelTh: "รอตรวจ", labelEn: "Staging" };
  }
}

export default function DataFactoryChatInboxTab() {
  const { locale } = useI18n();
  const th = locale === "th";
  const { ready, session } = useAuthSession();
  const { pushToast } = useToast();
  const queryClient = useQueryClient();

  const [statusFilter, setStatusFilter] = useState<"" | IngestStatus>("");
  const [botFilter, setBotFilter] = useState("");
  const [draftCorrections, setDraftCorrections] = useState<Record<string, string>>({});
  const [exportResult, setExportResult] = useState<ExportIngestResponse | null>(null);

  const isOwner = session?.role === "owner" || Boolean(session?.roles?.includes("owner"));

  const botsQuery = useQuery({
    queryKey: botsQueryKey,
    queryFn: listBots,
    enabled: ready,
    staleTime: 30_000,
    retry: false,
  });

  const ingestQuery = useQuery({
    queryKey: ["ai", "data-factory", "ingest", statusFilter, botFilter],
    queryFn: () => listIngestItems({ status: statusFilter, bot_id: botFilter, limit: 50 }),
    enabled: ready,
    staleTime: 10_000,
    retry: false,
  });

  const patchMutation = useMutation({
    mutationFn: ({ id, body }: { id: string; body: { status?: IngestStatus; corrected_reply?: string; share_with_org?: boolean } }) =>
      patchIngestItem(id, body),
    onSuccess: (_res, vars) => {
      setDraftCorrections((prev) => {
        if (!(vars.id in prev)) return prev;
        const next = { ...prev };
        delete next[vars.id];
        return next;
      });
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "ingest"] });
      if (vars.body.share_with_org) {
        pushToast(th ? "แชร์รายการนี้เข้า Data Factory องค์กรแล้ว" : "Shared item to organization Data Factory", "success");
      } else if (vars.body.status === "approved") {
        pushToast(th ? "อนุมัติเข้าชุดเทรนแล้ว" : "Approved for training set", "success");
      } else if (vars.body.status === "rejected") {
        pushToast(th ? "คัดรายการออกแล้ว" : "Marked as rejected", "success");
      }
    },
    onError: (err) => pushToast(benchmarkApiErrorText(err, th), "error"),
  });

  const exportMutation = useMutation({
    mutationFn: () => exportIngestDataset(botFilter),
    onSuccess: (res) => {
      setExportResult(res);
      pushToast(
        th
          ? `ส่งออกชุดเทรน ${res.exported_count.toLocaleString()} รายการ (กันข้อสอบรั่ว ${res.eval_leak_blocked_count.toLocaleString()} รายการ)`
          : `Exported ${res.exported_count.toLocaleString()} items (${res.eval_leak_blocked_count.toLocaleString()} eval leaks blocked)`,
        "success",
      );
    },
    onError: (err) => pushToast(benchmarkApiErrorText(err, th), "error"),
  });

  const counts = ingestQuery.data?.counts ?? { staging: 0, approved: 0, correction_needed: 0, rejected: 0 };
  const items: IngestItem[] = ingestQuery.data?.items ?? [];
  const bots = botsQuery.data?.items ?? [];

  const botName = (id: string) => bots.find((b) => b.id === id)?.name ?? (id || (th ? "ทุกบอท" : "All bots"));

  const metrics: MetricItem[] = [
    {
      key: "staging",
      label: th ? "รอตรวจ" : "Staging",
      value: counts.staging.toLocaleString(),
      subtitle: th ? "แชทที่ผ่านการคัดกรองเบื้องต้น" : "Redacted chats awaiting review",
      tone: "info",
      testId: "df-metric-staging",
    },
    {
      key: "correction_needed",
      label: th ? "ต้องแก้ไขจากคำติชมไม่ถูกใจ" : "Needs correction",
      value: counts.correction_needed.toLocaleString(),
      badge: counts.correction_needed > 0 ? (th ? "เร่งด่วน" : "Action needed") : undefined,
      subtitle: th ? "ผู้ใช้กดไม่ถูกใจ รอแก้คำตอบ" : "Flagged by negative feedback",
      tone: counts.correction_needed > 0 ? "danger" : "warning",
      testId: "df-metric-correction",
    },
    {
      key: "approved",
      label: th ? "อนุมัติแล้ว" : "Approved",
      value: counts.approved.toLocaleString(),
      subtitle: th ? "พร้อมส่งออกเข้าชุดเทรน" : "Ready for training export",
      tone: "positive",
      testId: "df-metric-approved",
    },
    {
      key: "rejected",
      label: th ? "คัดออก" : "Rejected",
      value: counts.rejected.toLocaleString(),
      subtitle: th ? "ไม่นำเข้าชุดเทรน" : "Excluded from training",
      tone: "warning",
      testId: "df-metric-rejected",
    },
  ];

  return (
    <div className="space-y-4 min-w-0" data-testid="df-chat-inbox-tab">
      <div className="cl-card space-y-3">
        <div className="cl-page-head">
          <div className="space-y-1 min-w-0">
            <h2 className="text-lg font-bold m-0">{th ? "แชทไหลเข้าคลัง" : "Chat Staging Inbox"}</h2>
            <p className="cl-page-sub">
              {th
                ? "คัดกรองคำถาม-คำตอบที่ซ่อนข้อมูลส่วนบุคคลแล้ว แก้ไขคำตอบที่ผู้ใช้กดไม่ถูกใจ และส่งออกชุดเทรนแบบกันข้อสอบรั่ว"
                : "Review auto-redacted chat turns, fix thumbs-down answers, and export eval-leak-protected training datasets."}
            </p>
          </div>
          <div className="cl-row flex-wrap">
            <button
              type="button"
              className="cl-btn min-h-[44px]"
              onClick={() => void ingestQuery.refetch()}
              disabled={ingestQuery.isFetching}
            >
              <RefreshCw size={14} />
              {th ? "รีเฟรช" : "Refresh"}
            </button>
            <button
              type="button"
              className="cl-btn cl-btn-primary min-h-[44px]"
              data-testid="df-ingest-export-btn"
              disabled={!botFilter || exportMutation.isPending}
              onClick={() => botFilter && exportMutation.mutate()}
            >
              <Download size={14} />
              {exportMutation.isPending
                ? th ? "กำลังส่งออก..." : "Exporting..."
                : th ? "ส่งออกชุดเทรน (กันข้อสอบรั่ว)" : "Export Training Set (Eval-Leak Guard)"}
            </button>
          </div>
        </div>

        <MetricStrip items={metrics} testId="df-inbox-metrics" ariaLabel={th ? "สรุปสถานะแชทไหลเข้าคลัง" : "Chat staging counts"} />

        {exportResult ? (
          <div
            className="flex flex-wrap items-center gap-2 rounded-[var(--radius-card)] border px-3 py-2.5 text-sm"
            style={{
              background: "var(--tone-positive-bg)",
              borderColor: "color-mix(in srgb, var(--tone-positive) 35%, transparent)",
              color: "var(--tone-positive)",
            }}
            data-testid="df-ingest-export-result"
            role="status"
          >
            <ShieldCheck size={16} />
            <strong className="tabular-nums">
              {th
                ? `ส่งออกสำเร็จ ${exportResult.exported_count.toLocaleString()} รายการ`
                : `Exported ${exportResult.exported_count.toLocaleString()} items`}
            </strong>
            <span
              className="cl-badge tabular-nums"
              style={{
                background: exportResult.eval_leak_blocked_count > 0 ? "var(--tone-warning-bg)" : "var(--glass-bg)",
                color: exportResult.eval_leak_blocked_count > 0 ? "var(--tone-warning)" : "var(--tone-positive)",
              }}
            >
              {th
                ? `กันข้อสอบรั่ว ${exportResult.eval_leak_blocked_count.toLocaleString()} รายการ`
                : `Eval leak blocked: ${exportResult.eval_leak_blocked_count.toLocaleString()}`}
            </span>
          </div>
        ) : null}

        <div className="flex flex-wrap items-center gap-2">
          <select
            aria-label={th ? "กรองตามสถานะ" : "Filter by status"}
            data-testid="df-inbox-status-filter"
            className="cl-select min-h-[44px]"
            value={statusFilter}
            onChange={(e) => setStatusFilter(e.target.value as "" | IngestStatus)}
          >
            {STATUS_FILTERS.map((f) => (
              <option key={f.value || "all"} value={f.value}>
                {th ? f.th : f.en}
              </option>
            ))}
          </select>
          <select
            aria-label={th ? "กรองตามบอท" : "Filter by bot"}
            data-testid="df-inbox-bot-filter"
            className="cl-select min-h-[44px]"
            value={botFilter}
            onChange={(e) => setBotFilter(e.target.value)}
          >
            <option value="">{th ? "ทุกบอท" : "All bots"}</option>
            {bots.map((b) => (
              <option key={b.id} value={b.id}>
                {b.name}
              </option>
            ))}
          </select>
        </div>
      </div>

      {ingestQuery.isError ? (
        <div className="cl-card space-y-2">
          <p className="cl-page-sub text-sm">{benchmarkApiErrorText(ingestQuery.error, th)}</p>
          {!forbidden(ingestQuery.error) && <button type="button" className="cl-btn min-h-[44px]" onClick={() => void ingestQuery.refetch()}>
            {th ? "ลองใหม่" : "Retry"}
          </button>}
        </div>
      ) : items.length === 0 && !ingestQuery.isLoading ? (
        <div className="cl-card cl-page-sub text-sm">
          {th ? "ยังไม่มีรายการแชทในตัวกรองนี้" : "No staged chat items match the selected filter."}
        </div>
      ) : (
        <div className="space-y-3">
          {items.map((item) => {
            const tone = statusToneStyle(item.status);
            const correctionValue = draftCorrections[item.id] ?? item.corrected_reply ?? "";
            const isBusy = patchMutation.isPending && patchMutation.variables?.id === item.id;
            return (
              <article
                key={item.id}
                data-testid={`df-ingest-item-${item.id}`}
                className="cl-card space-y-3 min-w-0"
                style={{
                  background: "var(--glass-bg)",
                  borderColor: "var(--glass-border)",
                  boxShadow: "var(--glass-shadow)",
                }}
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1.5 min-w-0">
                    <span
                      className="cl-badge"
                      style={{ color: tone.fg, background: tone.bg, borderColor: "transparent" }}
                    >
                      {item.status === "correction_needed" ? <ThumbsDown size={12} /> : null}
                      {th ? tone.labelTh : tone.labelEn}
                    </span>
                    <span className="cl-badge">{botName(item.bot_id)}{item.bot_version != null ? ` · v${item.bot_version}` : ""}</span>
                    {item.source_role_scope?.length ? (
                      <span className="cl-badge">{th ? `สิทธิ์: ${item.source_role_scope}` : `Role: ${item.source_role_scope}`}</span>
                    ) : null}
                    {item.source_branch_code ? (
                      <span className="cl-badge">{th ? `สาขา: ${item.source_branch_code}` : `Branch: ${item.source_branch_code}`}</span>
                    ) : null}
                    {item.tool_verified ? (
                      <span
                        className="cl-badge"
                        style={{ color: "var(--tone-positive)", background: "var(--tone-positive-bg)", borderColor: "transparent" }}
                      >
                        <ShieldCheck size={12} />
                        {th ? "ยืนยันจากเครื่องมือแล้ว" : "Tool verified"}
                      </span>
                    ) : null}
                    {item.is_owner_private ? (
                      <span
                        className="cl-badge"
                        style={{ color: "var(--tone-warning)", background: "var(--tone-warning-bg)", borderColor: "transparent" }}
                        data-testid={`df-ingest-private-${item.id}`}
                      >
                        <Lock size={12} />
                        {th ? "ส่วนตัว Owner" : "Owner private"}
                      </span>
                    ) : null}
                  </div>
                  {item.is_owner_private && isOwner ? (
                    <button
                      type="button"
                      className="cl-btn min-h-[44px]"
                      data-testid={`df-ingest-share-${item.id}`}
                      disabled={isBusy}
                      onClick={() => patchMutation.mutate({ id: item.id, body: { share_with_org: true } })}
                    >
                      <Share2 size={14} />
                      {th ? "แชร์เข้า Data Factory องค์กร" : "Share to Org Data Factory"}
                    </button>
                  ) : null}
                </div>

                <div className="grid gap-2.5 md:grid-cols-2 min-w-0">
                  <div className="rounded-xl border border-[var(--border)] bg-[var(--card-alt)] p-3 min-w-0">
                    <div className="text-sm font-semibold mb-1">
                      {th ? "คำถาม (ซ่อนข้อมูลลับแล้ว)" : "Redacted prompt"}
                    </div>
                    <p className="m-0 text-[1.125rem] leading-relaxed whitespace-pre-wrap wrap-anywhere">{item.redacted_prompt}</p>
                  </div>
                  <div className="rounded-xl border border-[var(--border)] bg-[var(--card-alt)] p-3 min-w-0">
                    <div className="text-sm font-semibold mb-1">
                      {th ? "คำตอบเดิมของบอท" : "Original bot reply"}
                    </div>
                    <p className="m-0 text-[1.125rem] leading-relaxed whitespace-pre-wrap wrap-anywhere">{item.redacted_reply}</p>
                  </div>
                </div>

                <div className="space-y-1.5 min-w-0">
                  <label htmlFor={`corr-${item.id}`} className="text-sm font-semibold block">
                    {th ? "คำตอบที่ถูกต้อง (สำหรับเทรนรอบถัดไป)" : "Corrected reply (for next training cycle)"}
                  </label>
                  <textarea
                    id={`corr-${item.id}`}
                    data-testid={`df-ingest-correction-${item.id}`}
                    className="cl-input w-full min-h-[68px]"
                    rows={2}
                    placeholder={th ? "พิมพ์คำตอบที่ถูกต้องหรือปล่อยว่างหากคำตอบเดิมถูกต้องแล้ว..." : "Type the corrected answer or leave blank if original reply is good..."}
                    value={correctionValue}
                    onChange={(e) => setDraftCorrections((prev) => ({ ...prev, [item.id]: e.target.value }))}
                  />
                </div>

                <div className="flex flex-wrap items-center gap-2">
                  <button
                    type="button"
                    className="cl-btn cl-btn-primary min-h-[44px]"
                    data-testid={`df-ingest-approve-${item.id}`}
                    disabled={isBusy}
                    onClick={() =>
                      patchMutation.mutate({
                        id: item.id,
                        body: {
                          status: "approved",
                          corrected_reply: correctionValue.trim() || undefined,
                        },
                      })
                    }
                  >
                    <CheckCircle2 size={14} />
                    {th ? "อนุมัติเข้าชุดเทรน" : "Approve for training"}
                  </button>
                  <button
                    type="button"
                    className="cl-btn min-h-[44px]"
                    data-testid={`df-ingest-reject-${item.id}`}
                    disabled={isBusy}
                    onClick={() => patchMutation.mutate({ id: item.id, body: { status: "rejected" } })}
                  >
                    <XCircle size={14} />
                    {th ? "คัดออก" : "Reject"}
                  </button>
                </div>
              </article>
            );
          })}
        </div>
      )}
    </div>
  );
}
