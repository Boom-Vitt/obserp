import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import {
  Box,
  Building2,
  ChevronRight,
  Factory,
  Languages,
  Pin,
  PinOff,
  Search,
  Sparkles,
  X,
} from "lucide-react";
import { useEffect, useState } from "react";
import { useAccess, useAuthSession } from "../../components/AuthGate";
import { fetchWorkspaceBrand, ObserpBrandMark } from "../../components/BrandMarks";
import { useDisplayMode } from "../../components/DisplayModeProvider";
import { useToast } from "../../components/ToastProvider";
import { useI18n } from "../../lib/i18n";
import { isNativeMobileShell } from "../../lib/platform";
import {
  MENU_CATEGORIES,
  fetchMenuPins,
  menuEntries,
  pinnedEntries,
  saveMenuPins,
  searchMenu,
  type MenuEntry,
} from "../../lib/menu";

function readIsMobileViewport(): boolean {
  if (typeof window === "undefined") return false;
  if (typeof window.matchMedia === "function") return window.matchMedia("(max-width: 768px)").matches;
  return typeof window.innerWidth === "number" && window.innerWidth > 0 && window.innerWidth <= 768;
}

export function MenuPage() {
  const { locale, toggleLocale } = useI18n();
  const th = locale === "th";
  const navigate = useNavigate();
  const { setMode } = useDisplayMode();
  const { ready, session } = useAuthSession();
  const { pushToast } = useToast();
  const queryClient = useQueryClient();
  const [query, setQuery] = useState("");
  const [narrowViewport, setNarrowViewport] = useState<boolean>(readIsMobileViewport);

  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const mq = window.matchMedia("(max-width: 768px)");
    const sync = () => setNarrowViewport(mq.matches);
    sync();
    if (typeof mq.addEventListener === "function") {
      mq.addEventListener("change", sync);
      return () => mq.removeEventListener("change", sync);
    }
    return undefined;
  }, []);

  const hide3d = isNativeMobileShell() || narrowViewport;

  // Same query key as AppShell, so the role comes from the shell's cached brand request.
  const brand = useQuery({ queryKey: ["workspace", "brand"], queryFn: fetchWorkspaceBrand, enabled: ready, staleTime: 60_000, retry: false });
  const pinsKey = ["workspace", "menu-pins", session?.org_id, session?.user_id];
  const pins = useQuery({ queryKey: pinsKey, queryFn: fetchMenuPins, enabled: ready });
  const save = useMutation({
    mutationFn: saveMenuPins,
    onSuccess: (keys) => queryClient.setQueryData(pinsKey, keys),
    onError: () => pushToast(th ? "บันทึกเมนูของฉันไม่สำเร็จ ลองอีกครั้ง" : "Could not save your pins. Try again.", "error"),
  });

  const roles = [session?.role, ...(session?.roles ?? [])];
  const role = roles.find(r => r === "owner" || r === "admin")
    ?? (roles.includes("technology_ops") ? "technology_ops" : session?.role ?? brand.data?.role);
  const access = useAccess(role);
  const entries = menuEntries(role, access);
  const pinnedKeys = pins.data ?? [];
  const label = (e: MenuEntry) => (th ? e.th : e.en);

  const canAsk = access.canPath("/ai");
  const canFactory = entries.some((e) => e.key === "data-factory");
  const canErp = access.canPath("/erp");

  const row = (entry: MenuEntry) => {
    const Icon = entry.icon;
    const pinned = pinnedKeys.includes(entry.key);
    return (
      <li key={entry.key} className="cl-menu-row">
        <Link to={entry.to as never} className="cl-menu-link" data-testid={`menu-item-${entry.key}`}>
          <Icon size={18} aria-hidden />
          <span>{label(entry)}</span>
        </Link>
        <button
          type="button"
          className={`cl-menu-pin${pinned ? " is-pinned" : ""}`}
          aria-pressed={pinned}
          aria-label={pinned ? (th ? `เลิกปักหมุด ${entry.th}` : `Unpin ${entry.en}`) : th ? `ปักหมุด ${entry.th}` : `Pin ${entry.en}`}
          data-testid={`menu-pin-${entry.key}`}
          disabled={!pins.isSuccess || save.isPending}
          onClick={() => save.mutate(pinned ? pinnedKeys.filter((k) => k !== entry.key) : [...pinnedKeys, entry.key])}
        >
          {pinned ? <PinOff size={16} aria-hidden /> : <Pin size={16} aria-hidden />}
        </button>
      </li>
    );
  };

  const results = searchMenu(entries, query);
  const mine = pinnedEntries(entries, pinnedKeys);

  return (
    <section className="cl-menu-page" aria-labelledby="menu-title">
      <div className="ob-menu-head">
        <div className="ob-menu-brand">
          <ObserpBrandMark size="sm" testId="menu-brandmark" />
          <h1 className="cl-page-title" id="menu-title" data-testid="page-title">
            {th ? "เมนูและเครื่องมือ" : "Tools & Menu"}
          </h1>
        </div>
        <div className="ob-menu-head-actions">
          <button
            type="button"
            className="ob-pill-btn ob-locale-pill"
            data-testid="menu-head-locale"
            aria-label={th ? "เปลี่ยนภาษาเป็น English" : "Switch language to Thai"}
            onClick={toggleLocale}
          >
            <Languages size={15} aria-hidden />
            <span>{th ? "TH" : "EN"}</span>
          </button>
          {!access.harness && !hide3d && access.canPath("/") ? (
            <button
              type="button"
              className="ob-pill-btn is-accent"
              data-testid="menu-3d-campus"
              onClick={() => {
                setMode("3d");
                void navigate({ to: "/" });
              }}
            >
              <Box size={15} aria-hidden />
              <span>{th ? "แคมปัส 3D" : "3D Campus"}</span>
            </button>
          ) : null}
        </div>
      </div>

      <label className="cl-menu-search">
        <Search size={16} aria-hidden />
        <input
          type="search"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder={th ? "ค้นหาเมนูหรือโมดูล..." : "Search menus or modules..."}
          aria-label={th ? "ค้นหาเมนู" : "Search the menu"}
          data-testid="menu-search"
        />
        {query ? (
          <button
            type="button"
            className="ob-menu-search-clear"
            aria-label={th ? "ล้างคำค้นหา" : "Clear search"}
            onClick={() => setQuery("")}
          >
            <X size={16} aria-hidden />
          </button>
        ) : null}
      </label>

      {query.trim() ? (
        results.length ? (
          <ul className="cl-menu-list cl-card" data-testid="menu-results">
            {results.map(row)}
          </ul>
        ) : (
          <p className="cl-page-sub" role="status">
            {th ? "ไม่พบเมนูที่ค้นหา" : "No menu entry matches"}
          </p>
        )
      ) : (
        <>
          {canAsk || canFactory || canErp ? (
            <div className="ob-hub-hero" data-testid="menu-workspace-hub">
              {canAsk ? (
                <Link to={"/ai" as never} className="ob-hub-hero-card is-primary" data-testid="menu-hub-ai">
                  <span className="ob-hub-icon">
                    <Sparkles size={19} aria-hidden />
                  </span>
                  <span>
                    <strong>{th ? "ถาม AI" : "Ask AI"}</strong>
                    <small>{th ? "ผู้ช่วยและคลังความรู้" : "AI coworker & KB"}</small>
                  </span>
                </Link>
              ) : null}
              {canFactory ? (
                <Link to={"/data-factory" as never} className="ob-hub-hero-card" data-testid="menu-hub-factory">
                  <span className="ob-hub-icon">
                    <Factory size={19} aria-hidden />
                  </span>
                  <span>
                    <strong>{th ? "โรงงานข้อมูล" : "Data Factory"}</strong>
                    <small>{th ? "แปลงเอกสารและเสียง" : "OCR, Vision & KB"}</small>
                  </span>
                </Link>
              ) : null}
              {canErp ? (
                <Link to={"/erp" as never} className="ob-hub-hero-card" data-testid="menu-hub-erp">
                  <span className="ob-hub-icon">
                    <Building2 size={19} aria-hidden />
                  </span>
                  <span>
                    <strong>{th ? "งาน/ERP" : "Work / ERP"}</strong>
                    <small>{th ? "โมดูลองค์กรทั้งหมด" : "All ERP modules"}</small>
                  </span>
                </Link>
              ) : null}
            </div>
          ) : null}

          <h2 className="cl-menu-heading">{th ? "เมนูของฉัน" : "My menu"}</h2>
          {pins.isError ? (
            <div className="cl-card cl-row" role="alert">
              {th ? "โหลดเมนูของฉันไม่ได้" : "Could not load your pins"}
              <button type="button" className="cl-btn" onClick={() => void pins.refetch()}>
                {th ? "ลองอีกครั้ง" : "Retry"}
              </button>
            </div>
          ) : mine.length ? (
            <div className="cl-menu-tiles" data-testid="menu-pinned">
              {mine.map((entry) => {
                const Icon = entry.icon;
                return (
                  <Link key={entry.key} to={entry.to as never} className="cl-menu-tile" data-testid={`menu-pinned-${entry.key}`}>
                    <span className="cl-quick-icon">
                      <Icon size={20} aria-hidden />
                    </span>
                    <span>{label(entry)}</span>
                  </Link>
                );
              })}
            </div>
          ) : (
            <p className="cl-page-sub" data-testid="menu-pinned-empty">
              {pins.isPending
                ? th ? "กำลังโหลด…" : "Loading…"
                : th ? "แตะหมุดข้างเมนูเพื่อเก็บไว้ตรงนี้" : "Tap the pin beside an entry to keep it here"}
            </p>
          )}

          <h2 className="cl-menu-heading">{th ? "หมวดทั้งหมด" : "All categories"}</h2>
          <ul className="cl-menu-categories">
            {MENU_CATEGORIES.map((category) => {
              const items = entries.filter((e) => e.category === category.key);
              if (!items.length && category.key !== "settings") return null;
              const Icon = category.icon;
              return (
                <li key={category.key}>
                  <details className="cl-card cl-menu-category" data-testid={`menu-category-${category.key}`}>
                    <summary>
                      <span className="ob-cat-icon" aria-hidden="true">
                        <Icon size={17} aria-hidden />
                      </span>
                      <span className="cl-menu-category-name">{th ? category.th : category.en}</span>
                      <span className="ob-cat-count">{items.length}</span>
                      <ChevronRight size={16} aria-hidden className="cl-menu-chevron" />
                    </summary>
                    <ul className="cl-menu-list">
                      {items.map(row)}
                      {category.key === "settings" ? (
                        <li className="cl-menu-row">
                          <button type="button" className="cl-menu-link" data-testid="menu-locale-toggle" onClick={toggleLocale}>
                            <Languages size={18} aria-hidden />
                            <span>{th ? "ภาษา: ไทย → English" : "Language: English → ไทย"}</span>
                          </button>
                        </li>
                      ) : null}
                    </ul>
                  </details>
                </li>
              );
            })}
          </ul>
        </>
      )}
    </section>
  );
}
