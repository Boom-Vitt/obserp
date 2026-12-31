import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import {
  Check,
  Copy,
  KeyRound,
  Plug,
  Plus,
  RefreshCw,
  ShieldCheck,
  Trash2,
  Upload,
} from "lucide-react";
import { useAuthSession } from "../AuthGate";
import { useToast } from "../ToastProvider";
import { useI18n } from "../../lib/i18n";
import { botsQueryKey, listBots } from "../../lib/aiBotsApi";
import {
  benchmarkApiErrorText,
  forbidden,
  createDataConnector,
  deleteDataConnector,
  listDataConnectors,
  syncDataConnector,
  type ConnectorKind,
  type DataConnector,
  type SyncConnectorResponse,
} from "../../lib/botBenchmarkApi";

function syncStatusStyle(status?: string | null): { fg: string; bg: string } {
  const s = (status ?? "").toLowerCase();
  if (s === "ok" || s === "synced" || s === "success") {
    return { fg: "var(--tone-positive)", bg: "var(--tone-positive-bg)" };
  }
  if (s === "error" || s === "failed" || s === "blocked") {
    return { fg: "var(--tone-danger)", bg: "var(--tone-danger-bg)" };
  }
  return { fg: "var(--tone-info)", bg: "var(--tone-info-bg)" };
}

export default function DataFactoryConnectorsTab({
  onOpenFileUpload,
}: {
  onOpenFileUpload?: () => void;
}) {
  const { locale } = useI18n();
  const th = locale === "th";
  const { ready } = useAuthSession();
  const { pushToast } = useToast();
  const queryClient = useQueryClient();

  const [name, setName] = useState("");
  const [kind, setKind] = useState<ConnectorKind>("rest_pull");
  const [endpointUrl, setEndpointUrl] = useState("");
  const [authHeaderName, setAuthHeaderName] = useState("");
  const [secret, setSecret] = useState("");
  const [targetBotId, setTargetBotId] = useState("");
  const [oneTimeSecret, setOneTimeSecret] = useState<{ name: string; secret: string } | null>(null);
  const [copiedSecret, setCopiedSecret] = useState(false);
  const [syncResults, setSyncResults] = useState<Record<string, SyncConnectorResponse>>({});

  const botsQuery = useQuery({
    queryKey: botsQueryKey,
    queryFn: listBots,
    enabled: ready,
    staleTime: 30_000,
    retry: false,
  });

  const connectorsQuery = useQuery({
    queryKey: ["ai", "data-factory", "connectors"],
    queryFn: listDataConnectors,
    enabled: ready,
    staleTime: 15_000,
    retry: false,
  });

  const createMutation = useMutation({
    mutationFn: () =>
      createDataConnector({
        name: name.trim(),
        kind,
        endpoint_url: kind === "rest_pull" ? endpointUrl.trim() : undefined,
        auth_header_name: authHeaderName.trim() || undefined,
        secret: secret.trim() || undefined,
        target_bot_id: targetBotId || undefined,
        enabled: true,
      }),
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "connectors"] });
      if (res.webhook_secret) {
        setOneTimeSecret({ name: res.item.name, secret: res.webhook_secret });
        setCopiedSecret(false);
      }
      setName("");
      setEndpointUrl("");
      setAuthHeaderName("");
      setSecret("");
      pushToast(
        th ? `เพิ่มการเชื่อมต่อ "${res.item.name}" แล้ว` : `Added connector "${res.item.name}"`,
        "success",
      );
    },
    onError: (err) => pushToast(benchmarkApiErrorText(err, th), "error"),
  });

  const syncMutation = useMutation({
    mutationFn: (id: string) => syncDataConnector(id),
    onSuccess: (res, id) => {
      setSyncResults((prev) => ({ ...prev, [id]: res }));
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "connectors"] });
      pushToast(
        th
          ? `ซิงก์เสร็จสิ้น: นำเข้า ${res.imported_count.toLocaleString()} / บล็อก ${res.blocked_count.toLocaleString()} รายการ`
          : `Sync finished: ${res.imported_count.toLocaleString()} imported / ${res.blocked_count.toLocaleString()} blocked`,
        "success",
      );
    },
    onError: (err) => pushToast(benchmarkApiErrorText(err, th), "error"),
  });

  const deleteMutation = useMutation({
    mutationFn: (id: string) => deleteDataConnector(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "connectors"] });
      pushToast(th ? "ลบการเชื่อมต่อแล้ว" : "Connector removed", "success");
    },
    onError: (err) => pushToast(benchmarkApiErrorText(err, th), "error"),
  });

  const bots = botsQuery.data?.items ?? [];
  const connectors: DataConnector[] = connectorsQuery.data?.items ?? [];
  const botLabel = (id?: string) => bots.find((b) => b.id === id)?.name ?? (id || (th ? "ทุกบอท" : "All bots"));

  const canSubmit = Boolean(name.trim() && (kind === "webhook_push" || endpointUrl.trim()) && !createMutation.isPending);
  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (!canSubmit) return;
    createMutation.mutate();
  };

  const handleCopySecret = async () => {
    if (!oneTimeSecret) return;
    try {
      await navigator.clipboard?.writeText(oneTimeSecret.secret);
      setCopiedSecret(true);
      pushToast(th ? "คัดลอก Webhook Secret แล้ว" : "Copied webhook secret", "success");
    } catch {
      pushToast(th ? "กรุณาคัดลอกคีย์ด้วยตนเอง" : "Please copy the secret manually", "error");
    }
  };

  return (
    <div className="space-y-4 min-w-0" data-testid="df-connectors-tab">
      {/* Security architecture banner + quick jump to existing file upload */}
      <div
        className="cl-card space-y-3"
        style={{
          background: "var(--glass-bg)",
          borderColor: "var(--glass-border)",
          boxShadow: "var(--glass-shadow)",
        }}
      >
        <div className="cl-page-head">
          <div className="space-y-1 min-w-0">
            <h2 className="text-lg font-bold m-0">{th ? "API ภายนอกและไฟล์" : "External APIs & Files"}</h2>
            <p className="cl-page-sub text-xs">
              {th
                ? "รวมทุกช่องทางนำเข้าข้อมูล: External API Pull, Signed Webhook Push และ File Uploads"
                : "Unified ingestion channels: External API Pull, Signed Webhook Push, and File Uploads."}
            </p>
          </div>
          {onOpenFileUpload ? (
            <button
              type="button"
              className="cl-btn min-h-[44px]"
              data-testid="df-jump-file-upload"
              onClick={onOpenFileUpload}
            >
              <Upload size={14} />
              {th ? "ไปที่อัปโหลดไฟล์ (.zip / .json / OCR)" : "Jump to File Upload (.zip / .json / OCR)"}
            </button>
          ) : null}
        </div>

        <div
          className="flex flex-wrap items-start gap-2.5 rounded-[var(--radius-card)] border p-3 text-sm"
          style={{
            background: "var(--tone-info-bg)",
            borderColor: "color-mix(in srgb, var(--tone-info) 30%, transparent)",
            color: "var(--tone-info)",
          }}
        >
          <ShieldCheck size={18} className="shrink-0 mt-0.5" />
          <div className="min-w-0 space-y-0.5">
            <strong className="block">
              {th
                ? "ป้องกันความปลอดภัย 4 ชั้นทุกช่องทางนำเข้า"
                : "4-Layer Security Gate on Every Ingest Path"}
            </strong>
            <span className="text-xs block" style={{ color: "var(--ink)" }}>
              {th
                ? "ข้อมูลจาก External API Pull, Signed Webhook Push และ File Uploads ทุกชุดต้องผ่าน filescan 4-layer + phiguard คัดกรองข้อมูลผู้ป่วย + SSRF protection ก่อนเข้าสู่ Data Factory"
                : "All External API Pull, Signed Webhook Push, and File Uploads pass filescan 4-layer scanning, phiguard PHI filtering, and SSRF protection before entering Data Factory."}
            </span>
          </div>
        </div>
      </div>

      {/* One-time webhook secret reveal */}
      {oneTimeSecret ? (
        <div
          className="cl-card space-y-2.5"
          style={{
            background: "var(--tone-warning-bg)",
            borderColor: "color-mix(in srgb, var(--tone-warning) 45%, transparent)",
          }}
          data-testid="df-webhook-secret-banner"
          role="alert"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <strong className="flex items-center gap-1.5 text-sm" style={{ color: "var(--tone-warning)" }}>
              <KeyRound size={16} />
              {th
                ? `Webhook Secret สำหรับ "${oneTimeSecret.name}" (แสดงครั้งเดียวเท่านั้น)`
                : `One-time Webhook Secret for "${oneTimeSecret.name}"`}
            </strong>
            <button type="button" className="cl-btn min-h-[44px]" onClick={() => setOneTimeSecret(null)}>
              {th ? "ปิด" : "Dismiss"}
            </button>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <code className="flex-1 min-w-0 break-all rounded-lg border border-[var(--border)] bg-[var(--card)] px-3 py-2 text-xs font-mono">
              {oneTimeSecret.secret}
            </code>
            <button
              type="button"
              className="cl-btn cl-btn-primary min-h-[44px]"
              data-testid="df-copy-webhook-secret"
              onClick={() => void handleCopySecret()}
            >
              {copiedSecret ? <Check size={14} /> : <Copy size={14} />}
              {copiedSecret ? (th ? "คัดลอกแล้ว" : "Copied") : (th ? "คัดลอก Secret" : "Copy Secret")}
            </button>
          </div>
        </div>
      ) : null}

      {/* Add Connector Form */}
      <form className="cl-card space-y-3" data-testid="df-connector-form" onSubmit={handleSubmit}>
        <strong className="text-base flex items-center gap-2">
          <Plus size={16} />
          {th ? "เพิ่มตัวเชื่อมต่อข้อมูลภายนอก" : "Add External Data Connector"}
        </strong>

        <div className="grid gap-3 md:grid-cols-2">
          <label className="space-y-1 text-xs font-semibold text-[var(--muted-ink)]">
            {th ? "ชื่อตัวเชื่อมต่อ" : "Connector name"}
            <input
              data-testid="df-conn-name"
              className="cl-input w-full min-h-[44px]"
              placeholder={th ? "เช่น HIS FAQ Feed หรือ CRM Webhook" : "e.g. HIS FAQ Feed or CRM Webhook"}
              value={name}
              onChange={(e) => setName(e.target.value)}
              required
            />
          </label>

          <label className="space-y-1 text-xs font-semibold text-[var(--muted-ink)]">
            {th ? "รูปแบบการเชื่อมต่อ" : "Connector type"}
            <select
              data-testid="df-conn-kind"
              className="cl-select w-full min-h-[44px]"
              value={kind}
              onChange={(e) => setKind(e.target.value as ConnectorKind)}
            >
              <option value="rest_pull">REST Pull (HTTPS)</option>
              <option value="webhook_push">Signed Webhook Push</option>
            </select>
          </label>

          {kind === "rest_pull" && <label className="space-y-1 text-xs font-semibold text-[var(--muted-ink)] md:col-span-2">
            {th ? "Endpoint URL (HTTPS เท่านั้น)" : "Endpoint URL (HTTPS only)"}
            <input
              data-testid="df-conn-url"
              type="url"
              className="cl-input w-full min-h-[44px]"
              placeholder="https://api.example.org/v1/knowledge"
              value={endpointUrl}
              onChange={(e) => setEndpointUrl(e.target.value)}
              required
            />
          </label>}

          <label className="space-y-1 text-xs font-semibold text-[var(--muted-ink)]">
            {th ? "Auth Header (ไม่บังคับ)" : "Auth Header (optional)"}
            <input
              data-testid="df-conn-auth-header"
              className="cl-input w-full min-h-[44px]"
              placeholder="Authorization"
              value={authHeaderName}
              onChange={(e) => setAuthHeaderName(e.target.value)}
            />
          </label>

          <label className="space-y-1 text-xs font-semibold text-[var(--muted-ink)]">
            {th ? "Secret / Token (บันทึกแบบ Write-Only)" : "Secret / Token (write-only)"}
            <input
              data-testid="df-conn-secret"
              type="password"
              className="cl-input w-full min-h-[44px]"
              placeholder={th ? "ระบบจะไม่แสดงคีย์ซ้ำหลังบันทึก" : "Never shown again after saving"}
              value={secret}
              onChange={(e) => setSecret(e.target.value)}
            />
          </label>

          <label className="space-y-1 text-xs font-semibold text-[var(--muted-ink)] md:col-span-2">
            {th ? "บอทปลายทาง (Target Bot)" : "Target Bot"}
            <select
              data-testid="df-conn-bot"
              className="cl-select w-full min-h-[44px]"
              value={targetBotId}
              onChange={(e) => setTargetBotId(e.target.value)}
            >
              <option value="">{th ? "คลังกลางองค์กร (ทุกบอท)" : "Shared organization store (all bots)"}</option>
              {bots.map((b) => (
                <option key={b.id} value={b.id}>
                  {b.name}
                </option>
              ))}
            </select>
          </label>
        </div>

        <button
          type="submit"
          className="cl-btn cl-btn-primary min-h-[44px]"
          data-testid="df-conn-submit"
          disabled={!canSubmit}
        >
          <Plug size={14} />
          {createMutation.isPending
            ? th ? "กำลังบันทึก..." : "Saving..."
            : th ? "เพิ่มตัวเชื่อมต่อ" : "Add Connector"}
        </button>
      </form>

      {/* Connector Cards */}
      {connectorsQuery.isError ? (
        <div className="cl-card space-y-2">
          <p className="cl-page-sub text-sm">{benchmarkApiErrorText(connectorsQuery.error, th)}</p>
          {!forbidden(connectorsQuery.error) && <button type="button" className="cl-btn min-h-[44px]" onClick={() => void connectorsQuery.refetch()}>
            {th ? "ลองใหม่" : "Retry"}
          </button>}
        </div>
      ) : connectors.length === 0 && !connectorsQuery.isLoading ? (
        <div className="cl-card cl-page-sub text-sm">
          {th
            ? "ยังไม่มีตัวเชื่อมต่อ API ภายนอก เพิ่มรายการแรกด้านบนเพื่อเริ่มดึงหรือรับข้อมูลอัตโนมัติ"
            : "No external API connectors configured yet. Add one above to pull or receive signed payloads."}
        </div>
      ) : (
        <div className="grid gap-3 md:grid-cols-2 min-w-0">
          {connectors.map((c) => {
            const st = syncStatusStyle(c.last_status);
            const lastRun = syncResults[c.id];
            const syncing = syncMutation.isPending && syncMutation.variables === c.id;
            const deleting = deleteMutation.isPending && deleteMutation.variables === c.id;
            return (
              <article
                key={c.id}
                data-testid={`df-connector-card-${c.id}`}
                className="cl-card space-y-3 min-w-0"
                style={{
                  background: "var(--glass-bg)",
                  borderColor: "var(--glass-border)",
                  boxShadow: "var(--glass-shadow)",
                }}
              >
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div className="min-w-0 space-y-1">
                    <strong className="text-base block break-words">{c.name}</strong>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="cl-badge">
                        {c.kind === "webhook_push" ? "Signed Webhook Push" : "REST Pull (HTTPS)"}
                      </span>
                      <span className="cl-badge">{botLabel(c.target_bot_id)}</span>
                      {c.has_secret ? (
                        <span className="cl-badge">
                          <KeyRound size={12} />
                          {th ? "ตั้งค่า Secret แล้ว" : "Secret set"}
                        </span>
                      ) : null}
                    </div>
                  </div>
                  <span
                    className="cl-badge"
                    style={{ color: st.fg, background: st.bg, borderColor: "transparent" }}
                  >
                    {c.last_status || (th ? "พร้อมใช้งาน" : "ready")}
                  </span>
                </div>

                <p className="m-0 text-xs font-mono text-[var(--muted-ink)] break-all">{c.kind === "webhook_push" ? `/api/v2/ai/data-factory/connectors/${encodeURIComponent(c.id)}/webhook` : c.endpoint_url}</p>

                <div className="flex flex-wrap items-baseline justify-between gap-2 rounded-xl border border-[var(--border)] bg-[var(--card-alt)] px-3 py-2">
                  <span className="text-xs font-semibold text-[var(--muted-ink)]">
                    {th ? "นำเข้าแล้ว" : "Imported"}
                  </span>
                  <strong className="text-2xl font-extrabold tabular-nums" style={{ color: "var(--tone-positive)" }}>
                    {c.last_imported_count.toLocaleString()} {th ? "รายการ" : "items"}
                  </strong>
                </div>

                {lastRun ? (
                  <div
                    className="flex flex-wrap items-center gap-2 text-xs font-semibold tabular-nums"
                    data-testid={`df-conn-sync-result-${c.id}`}
                    role="status"
                  >
                    <span
                      className="cl-badge"
                      style={{ color: "var(--tone-positive)", background: "var(--tone-positive-bg)", borderColor: "transparent" }}
                    >
                      {th ? `นำเข้า ${lastRun.imported_count.toLocaleString()}` : `Imported ${lastRun.imported_count.toLocaleString()}`}
                    </span>
                    <span
                      className="cl-badge"
                      style={{
                        color: lastRun.blocked_count > 0 ? "var(--tone-warning)" : "var(--tone-info)",
                        background: lastRun.blocked_count > 0 ? "var(--tone-warning-bg)" : "var(--tone-info-bg)",
                        borderColor: "transparent",
                      }}
                    >
                      {th ? `บล็อก ${lastRun.blocked_count.toLocaleString()}` : `Blocked ${lastRun.blocked_count.toLocaleString()}`}
                    </span>
                  </div>
                ) : null}

                <div className="flex flex-wrap items-center gap-2">
                  {c.kind !== "webhook_push" && <button
                    type="button"
                    className="cl-btn cl-btn-primary min-h-[44px]"
                    data-testid={`df-conn-sync-${c.id}`}
                    disabled={syncing}
                    onClick={() => syncMutation.mutate(c.id)}
                  >
                    <RefreshCw size={14} />
                    {syncing ? (th ? "กำลังซิงก์..." : "Syncing...") : (th ? "ซิงก์ตอนนี้" : "Sync Now")}
                  </button>}
                  <button
                    type="button"
                    className="cl-btn min-h-[44px]"
                    data-testid={`df-conn-delete-${c.id}`}
                    disabled={deleting}
                    onClick={() => deleteMutation.mutate(c.id)}
                  >
                    <Trash2 size={14} />
                    {th ? "ลบ" : "Delete"}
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
