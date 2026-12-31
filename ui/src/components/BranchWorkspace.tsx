import { QueryClient, QueryClientProvider, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { clearAppCache, persistAppCache, setAppCacheScope } from "../lib/appCache";
import { branchEndpoint, branchTree, readContext, selectBranch, type BranchDirectory } from "../lib/branches";
import { useI18n } from "../lib/i18n";
import { lockWorkspace, setWorkspace, SCOPE_CHANGED } from "../lib/workspaceFetch";
import type { SessionInfo } from "./AuthGate";
import type { BranchNode, BranchView } from "./OrganizationBranches";

const RESUME_COOLDOWN_MS = 30_000;
let mountedWorkspaces = 0; // the saved cache is wiped once no workspace is left (sign-out), not on a StrictMode remount

interface Snapshot {
  version: number;
  directory: BranchDirectory;
  roots: BranchNode[];
  session: SessionInfo;
  cache: QueryClient;
}

/** Protected routes mount only after the session and directory agree on the operating location. */
export function BranchWorkspace({ initial, checkSession, children }: {
  initial: SessionInfo;
  checkSession: () => Promise<unknown>;
  children: (session: SessionInfo, branches: BranchView) => ReactNode;
}) {
  const parentCache = useQueryClient();
  const { t } = useI18n();
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
  const saved = useRef<Snapshot | null>(null);
  const [phase, setPhase] = useState<"loading" | "ready" | "switching" | "error">("loading");
  const [notice, setNotice] = useState<"branchSwitchError" | "branchWritePending" | null>(null);
  const version = useRef(0);
  const switching = useRef(false);
  const channel = useRef<BroadcastChannel | null>(null);
  const stopPersist = useRef<(() => void) | undefined>(undefined);

  const refresh = useCallback(async (force: boolean, choice?: { orgId: string; code: string | null; remember?: boolean }, reuseInitial = false) => {
    if (switching.current) return;
    const previous = saved.current;
    if (choice && previous?.cache.isMutating()) { setNotice("branchWritePending"); return; }
    const id = ++version.current;
    if (choice || force) switching.current = true;
    let failed = false;
    try {
      if (force || choice) {
        setPhase(choice ? "switching" : "loading");
        await lockWorkspace();
        if (version.current !== id) return;
      }
      if (choice) {
        setNotice(null);
        try {
          await selectBranch(choice.orgId, choice.code, choice.remember);
        } catch { failed = true; }
        // A lost response can still mean a committed change. Reconcile both tabs on either result.
        channel.current?.postMessage("refresh");
      }
      for (let attempt = 0; attempt < 2; attempt++) {
        // Initial mount already has the freshly fetched session from AuthGate; only re-fetch on mismatch or later refreshes.
        const [session, directory] = attempt === 0 && reuseInitial
          ? [initial, await readContext<BranchDirectory>(branchEndpoint)]
          : await Promise.all([
              readContext<SessionInfo>("/api/auth/session"),
              readContext<BranchDirectory>(branchEndpoint),
            ]);
        if (version.current !== id) return;
        if (!session.authenticated || session.needs_mfa || initial.user_id !== session.user_id ||
            initial.session_id !== session.session_id || initial.org_id !== session.org_id) {
          setPhase("loading");
          clearAppCache();
          await lockWorkspace();
          if (version.current !== id) return;
          await checkSession();
          return;
        }
        if (session.org_id !== directory.org_id || session.operating_site !== directory.selected_site_code) continue;
        const roots = branchTree(directory);
        if (!force && !choice && previous && JSON.stringify([previous.session, previous.directory]) === JSON.stringify([session, directory])) return;
        const next = { version: id, directory, roots, session, cache: new QueryClient({ defaultOptions: parentCache.getDefaultOptions() }) };
        // Saved chats and lists paint at once and revalidate; another org, user or site starts empty.
        await setAppCacheScope(JSON.stringify([session.org_id, session.user_id, session.operating_site]));
        if (version.current !== id) return;
        stopPersist.current?.();
        stopPersist.current = persistAppCache(next.cache);
        previous?.cache.clear();
        saved.current = next;
        setWorkspace({ orgId: directory.org_id, site: directory.selected_site_code });
        setSnapshot(next);
        if (failed) setNotice("branchSwitchError");
        setPhase("ready");
        return;
      }
      throw new Error("Session and branch selection changed");
    } catch {
      if (version.current !== id) return;
      void lockWorkspace();
      previous?.cache.clear();
      setPhase("error");
    } finally {
      if (version.current === id) switching.current = false;
    }
  }, [initial, checkSession, parentCache]);

  useEffect(() => {
    mountedWorkspaces++;
    void refresh(true, undefined, true);
    let lastResumeAt = -Infinity;
    const focus = () => {
      if (document.visibilityState !== "visible") return;
      const now = Date.now();
      if (now - lastResumeAt < RESUME_COOLDOWN_MS) return;
      lastResumeAt = now;
      void refresh(false);
    };
    const reconcile = () => { void refresh(true); };
    const bus = typeof BroadcastChannel === "function" ? new BroadcastChannel("obserp-branch:" + initial.org_id + ":" + initial.user_id) : null;
    channel.current = bus;
    bus?.addEventListener("message", reconcile);
    window.addEventListener(SCOPE_CHANGED, reconcile);
    window.addEventListener("focus", focus);
    document.addEventListener("visibilitychange", focus);
    return () => {
      version.current++;
      switching.current = false;
      bus?.close();
      channel.current = null;
      window.removeEventListener(SCOPE_CHANGED, reconcile);
      window.removeEventListener("focus", focus);
      document.removeEventListener("visibilitychange", focus);
      stopPersist.current?.();
      stopPersist.current = undefined;
      saved.current?.cache.clear();
      saved.current = null;
      setWorkspace();
      mountedWorkspaces--;
      setTimeout(() => { if (!mountedWorkspaces) clearAppCache(); }, 0);
    };
  }, [initial, refresh]);

  if (phase !== "ready" || !snapshot) return <section className="cl-card" aria-live="polite">
    {phase === "error" ? <><p role="alert">{t("branchLoadError")}</p><button type="button" className="cl-btn" onClick={() => void refresh(true)}>{t("retry")}</button></>
      : <p role="status">{t(phase === "switching" ? "switchingBranch" : "loadingWorkspace")}</p>}
  </section>;
  const { directory, roots, session, cache } = snapshot;
  const view: BranchView = {
    roots, selectedId: directory.selected_site_code, switching: false,
    selection: directory.selection, error: notice ? t(notice) : undefined,
    remembered: directory.remembered === true,
    sites: directory.branches.map(site => ({ code: site.site_code, name: site.name, address: site.address, selectable: site.selectable })),
    select: (code, remember) => {
      if (code === null ? directory.selection !== "saved" && remember === undefined : !directory.branches.some(site => site.site_code === code && site.selectable)) return;
      void refresh(true, { orgId: directory.org_id, code, remember });
    },
  };
  return <QueryClientProvider key={snapshot.version} client={cache}>{children(session, view)}</QueryClientProvider>;
}
