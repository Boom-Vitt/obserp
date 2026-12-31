import { PhoneAddress } from "./PhoneConnection";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Copy, Link2, RefreshCw, Shield, Smartphone, Trash2 } from "lucide-react";
import { useState } from "react";
import { fetchJSON, HttpError } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { useAuthSession } from "../AuthGate";
import { useToast } from "../ToastProvider";

export interface TailscaleStatus {
  available: boolean;
  backend_state?: string;
  running: boolean;
  host_name?: string;
  dns_name?: string;
  magic_dns_suffix?: string;
  tailscale_ips?: string[];
  serve_ready: boolean;
  origin?: string;
  cli_hint?: string;
  reason?: string;
  can_manage?: boolean;
  /** Owner, admin and network roles only: the list names phones and the address they reach this Mac on. */
  can_view_devices?: boolean;
}

interface PairedDevice {
  id: string;
  org_id: string;
  name: string;
  origin: string;
  platform: string;
  paired_at: string;
  last_seen: string;
}

export function TailscaleConnectionCard() {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const { ready } = useAuthSession();
  const { pushToast } = useToast();
  const queryClient = useQueryClient();

  const [servePort, setServePort] = useState<443 | 8443>(443);
  const [copiedField, setCopiedField] = useState<string | null>(null);

  const statusQuery = useQuery({
    queryKey: ["network", "tailscale"],
    queryFn: () => fetchJSON<TailscaleStatus>("/api/v2/network/tailscale"),
    enabled: ready,
    staleTime: 15_000,
    retry: false,
  });

  const canViewDevices = !statusQuery.isError && statusQuery.data?.can_view_devices === true;
  const devicesQuery = useQuery({
    queryKey: ["network", "tailscale", "devices"],
    queryFn: () => fetchJSON<{ devices: PairedDevice[] }>("/api/v2/network/tailscale/devices"),
    enabled: ready && canViewDevices,
    staleTime: 15_000,
    retry: false,
  });

  const serveMutation = useMutation({
    mutationFn: (port: 443 | 8443) =>
      fetchJSON<TailscaleStatus>("/api/v2/network/tailscale/serve", {
        method: "POST",
        body: JSON.stringify({ port }),
      }),
    onSuccess: (result) => {
      void queryClient.invalidateQueries({ queryKey: ["network", "tailscale"] });
      if (result?.available !== true || result.running !== true || result.serve_ready !== true || !result.origin) {
        pushToast(th ? "ยังยืนยันลิงก์ HTTPS ไม่ได้" : "HTTPS link not confirmed", "error");
        return;
      }
      pushToast(th ? "เปิดลิงก์ HTTPS สำเร็จ" : "HTTPS link is on", "success");
    },
    onError: (err: Error) => {
      pushToast(err.message, "error");
    },
  });

  const revokeMutation = useMutation({
    mutationFn: async (id: string) => {
      return fetchJSON<{ devices: PairedDevice[] }>(
        `/api/v2/network/tailscale/devices?id=${encodeURIComponent(id)}`,
        { method: "DELETE" },
      );
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["network", "tailscale", "devices"] });
      pushToast(th ? "เพิกถอนอุปกรณ์แล้ว" : "Paired device revoked", "success");
    },
    onError: (err: Error) => {
      pushToast(err.message, "error");
    },
  });

  const copyText = async (key: string, value: string | undefined) => {
    if (!value) return;
    try {
      await navigator.clipboard.writeText(value);
      setCopiedField(key);
      setTimeout(() => setCopiedField((prev) => (prev === key ? null : prev)), 2000);
    } catch {
      pushToast(th ? "ไม่สามารถคัดลอกลงคลิปบอร์ดได้" : "Clipboard copy failed", "error");
    }
  };

  if (statusQuery.error instanceof HttpError && statusQuery.error.status === 404) {
    return <p className="cl-page-sub" role="status">{th ? "เซิร์ฟเวอร์นี้ไม่รองรับการตั้งค่า Tailscale" : "This server does not support Tailscale setup."}</p>;
  }
  const ts = statusQuery.isError ? undefined : statusQuery.data;
  const online = ts?.available === true && ts.running === true;
  const origin = online && ts.serve_ready === true && typeof ts.origin === "string" ? ts.origin : undefined;
  const devices = devicesQuery.data?.devices ?? [];
  const canManage = ts?.can_manage === true;

  const badgeLabel = (() => {
    if (statusQuery.isError || (!statusQuery.isPending && typeof ts?.available !== "boolean")) return th ? "ตรวจสถานะไม่ได้" : "Status unavailable";
    if (statusQuery.isPending) return th ? "กำลังตรวจ..." : "Checking...";
    if (!ts?.available) return th ? "ไม่พบ Tailscale บนเซิร์ฟเวอร์" : "Tailscale not found on the server";
    if (!ts.running) return th ? "ออฟไลน์" : "Offline";
    if (origin) return th ? "พร้อมเชื่อมต่อ" : "Ready";
    return th ? "เชื่อมต่อแล้ว · ยังไม่เปิดลิงก์ HTTPS" : "Connected · HTTPS link off";
  })();

  return (
    <div className="cl-card min-w-0 max-w-full [overflow-wrap:anywhere] cl-tailscale-card space-y-3" data-testid="tailscale-card">
      <div className="cl-page-head flex-wrap [&>*]:min-w-0">
        <div className="space-y-1">
          <strong className="flex items-center gap-2 text-sm">
            <Shield size={15} />
            {t("tailscaleCardTitle")}
          </strong>
          <p className="cl-page-sub text-xs">{t("tailscaleCardSub")}</p>
        </div>
        <span className="cl-badge" role="status" data-testid="tailscale-status-badge">
          <span className="cl-badge-dot" aria-hidden="true" />
          {statusQuery.isFetching ? (th ? "กำลังตรวจ…" : "Checking…") : badgeLabel}
        </span>
        <button type="button" className="cl-btn" data-testid="tailscale-refresh" disabled={!ready || statusQuery.isFetching}
          onClick={() => void queryClient.invalidateQueries({ queryKey: ["network", "tailscale"] })}>
          <RefreshCw size={14} aria-hidden />
          {t(statusQuery.isError ? "retry" : "refresh")}
        </button>
      </div>

      {online && <PhoneAddress />}
      {ts && !online && <p className="cl-page-sub text-xs">
        {th ? "ตรวจสอบว่าเซิร์ฟเวอร์ติดตั้ง Tailscale และลงชื่อเข้าใช้แล้ว จากนั้นกดรีเฟรช" : "Check that Tailscale is installed and signed in on the server, then refresh."}
      </p>}
      {online && <details className="space-y-3" data-testid="tailscale-advanced">
        <summary className="text-xs">{th ? "ตั้งค่าขั้นสูง" : "Advanced"}</summary>
        <div className="space-y-3 pt-2">
          <div className="cl-tailscale-meta">
            {origin && <div>
              <span className="cl-page-sub text-xs">{th ? "ลิงก์ HTTPS ในเครือข่ายส่วนตัว" : "Private-network HTTPS link"}</span>
              <div className="cl-row min-w-0 flex-wrap">
                <code className="cl-tailscale-code min-w-0 max-w-full overflow-x-auto" data-testid="tailscale-origin">
                  {origin}
                </code>
                <button
                  type="button"
                  className="cl-btn"
                  onClick={() => void copyText("origin", origin)}
                >
                  {copiedField === "origin" ? <Check size={13} /> : <Copy size={13} />}
                  <span>{t("tailscaleCopyOrigin")}</span>
                </button>
              </div>
              {origin.endsWith(":8443") && <p className="cl-page-sub text-xs">
                {th ? "ลิงก์นี้ใช้ในเบราว์เซอร์ แอปมือถือต้องใช้พอร์ต 443" : "Use this link in a browser. The mobile app requires port 443."}
              </p>}
            </div>}

            <div>
              <span className="cl-page-sub text-xs">{th ? "ชื่อเครื่องและที่อยู่ในเครือข่าย" : "Machine name and network address"}</span>
              <div className="text-xs font-medium tabular-nums">
                {ts.host_name || ts.dns_name || "—"}
                {ts?.tailscale_ips && ts.tailscale_ips.length > 0 ? ` · ${ts.tailscale_ips[0]}` : ""}
              </div>
            </div>
          </div>

          {/* The server's reason is English; in Thai the status badge already says the same. */}
          {ts?.reason && !ts.serve_ready && !th ? (
            <div className="cl-page-sub text-xs" data-testid="tailscale-reason">
              {ts.reason}
            </div>
          ) : null}

          {/* The command is copied, not shown: no terminal text on the page (hover shows it to an admin). */}
          {canManage && ts.cli_hint && !origin ? (
            <div className="cl-tailscale-cli">
              <button
                type="button"
                className="cl-btn"
                title={ts.cli_hint}
                onClick={() => void copyText("cli", ts.cli_hint)}
              >
                {copiedField === "cli" ? <Check size={13} /> : <Copy size={13} />}
                <span>{t("tailscaleCopyCli")}</span>
              </button>
            </div>
          ) : null}

          {canManage ? (
            <div className="cl-row min-w-0 flex-wrap">
              <select
                aria-label={th ? "พอร์ตลิงก์ HTTPS" : "HTTPS link port"}
                className="cl-select"
                value={servePort}
                onChange={(e) => setServePort(Number(e.target.value) === 8443 ? 8443 : 443)}
              >
                <option value={443}>HTTPS :443</option>
                <option value={8443}>HTTPS :8443</option>
              </select>
              <button
                type="button"
                className="cl-btn"
                data-testid="tailscale-serve-btn"
                disabled={serveMutation.isPending || statusQuery.isFetching}
                onClick={() => serveMutation.mutate(servePort)}
              >
                <Link2 size={14} aria-hidden />
                <span>{t("tailscaleEnableServe")}</span>
              </button>
            </div>
          ) : null}
        </div>
      </details>}

      {canViewDevices ? (
        <div className="space-y-2 pt-1">
          <strong className="flex items-center gap-2 text-xs">
            <Smartphone size={14} />
            {t("tailscalePairedDevices")}
          </strong>
          {devicesQuery.isError ? (
            <p className="cl-page-sub text-xs" role="alert">{devicesQuery.error.message}</p>
          ) : devicesQuery.isPending ? (
            <p className="cl-page-sub text-xs">{t("loadingWorkspace")}</p>
          ) : devices.length === 0 ? (
            <p className="cl-page-sub text-xs">{t("tailscaleNoDevices")}</p>
          ) : (
            <div className="cl-device-list">
              {devices.map((dev) => (
                <div key={dev.id} className="cl-device-row" data-testid="tailscale-device-row">
                  <div className="text-xs">
                    <strong>{dev.name}</strong>
                    <div className="cl-page-sub">
                      {dev.platform} · {dev.origin}
                    </div>
                  </div>
                  {canManage ? (
                    <button
                      type="button"
                      className="cl-btn"
                      disabled={revokeMutation.isPending}
                      onClick={() => revokeMutation.mutate(dev.id)}
                    >
                      <Trash2 size={13} aria-hidden />
                      <span>{t("tailscaleRevoke")}</span>
                    </button>
                  ) : null}
                </div>
              ))}
            </div>
          )}
        </div>
      ) : null}
    </div>
  );
}
