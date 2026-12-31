import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ShieldCheck, Wallet, Warehouse } from "lucide-react";
import { useEffect, useState, type KeyboardEvent, type ReactNode } from "react";
import { useAccess, useAuthSession } from "../../components/AuthGate";
import { SaleDetail } from "../../components/BusinessActions";
import { DoctorFeePanel } from "../../components/hospital/DoctorFeePanel";
import { applySimLedger, createSimLedger, fmtMinor, HospitalIngestError, sum, type BiomedAsset, type SimLedger } from "../../components/hospital/engine";
import { SCOPE_IDS, type ScopeId } from "../../components/hospital/fixtures";
import "../../components/hospital/hospital.css";
import { LongstayPanel, occupancyBps } from "../../components/hospital/LongstayPanel";
import {
  DoctorFeeStatementForm, LongstayWorkflowForms, PharmacyDispenseForm, VATPeriodForm,
} from "../../components/hospital/HospitalWorkflowForms";
import { MixedVatPanel } from "../../components/hospital/MixedVatPanel";
import { alertCount, PharmacyBiomedPanel } from "../../components/hospital/PharmacyBiomedPanel";
import { errorAdvice, HospitalUnavailableError, ingestHis, loadOverview, useRequestGuard } from "../../components/hospital/source";
import { TieOutPanel, type IngestLogEntry } from "../../components/hospital/TieOutPanel";
import { fmtDate, useTx, type Bilingual } from "../../components/hospital/ui";
import { fetchErpOverview } from "../../lib/erpSuiteApi";
import { HospitalAuthError } from "../../lib/hospitalApi";
import { allowedTabs, HOSPITAL_TAB_MODULES } from "../../lib/access";
import { useI18n } from "../../lib/i18n";

type TabId = keyof typeof HOSPITAL_TAB_MODULES;
// A submission carries the source, ledger and guard check it was made under: a paused mutation
// resumes with the latest render's options, so it must not read them from there (T3 fix r4).
// It carries a reader of the editor's draft, never the raw HL7: a paused mutation keeps its
// variables until it resumes, and the text must not outlive the editor (T3 fix r5).
type IngestVars = { draft: () => string | null; live: boolean; ledger: SimLedger | null; current: () => boolean };

const SCOPE_LABEL: Record<ScopeId, Bilingual> = {
  group: { th: "ทั้งกลุ่ม", en: "Whole group" },
  longstay: { th: "ธุรกิจดูแลระยะยาว", en: "Long-stay care business" },
  new_hospital: { th: "โรงพยาบาลใหม่ Q3 2570", en: "New Hospital, Q3 2027" },
};

const SCOPE_ENTITY: Record<ScopeId, string | null> = {
  group: null,
  longstay: "LONGSTAY",
  new_hospital: "DGH-NEW",
};

export function HospitalPage() {
  const { ready } = useAuthSession();
  const { t } = useI18n();
  const { th, tx, pick } = useTx();
  const queryClient = useQueryClient();
  const access = useAccess();
  const TAB_IDS = allowedTabs(HOSPITAL_TAB_MODULES, access);
  const [scopeId, setScopeId] = useState<ScopeId>("group");
  const readUrlTab = (): TabId => {
    const search = typeof window !== "undefined" ? window.location?.search : "";
    if (search) {
      const param = new URLSearchParams(search).get("tab") as TabId | null;
      if (param && TAB_IDS.includes(param)) return param;
    }
    return TAB_IDS[0] ?? "tieout";
  };
  const [tab, setTab] = useState<TabId>(readUrlTab);
  useEffect(() => {
    if (typeof window === "undefined" || typeof window.addEventListener !== "function") return;
    const onPop = () => setTab(readUrlTab());
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, []);
  const [demoLedger, setDemoLedger] = useState<SimLedger | null>(null);
  const [ingestLog, setIngestLog] = useState<IngestLogEntry[]>([]);
  const [ingestError, setIngestError] = useState<string | null>(null);

  const canCmms = access.can("cmms");
  const erpCmms = useQuery({
    queryKey: ["erp-suite", "overview"],
    queryFn: fetchErpOverview,
    enabled: ready && canCmms,
    staleTime: 30_000,
    retry: false,
  });

  const overview = useQuery({
    queryKey: ["hospital", "overview"],
    queryFn: async ({ signal }) => {
      const current = guard.begin(signal);
      try {
        return await loadOverview();
      } catch (err) {
        // A refusal also drops the figures it refused, so a later failure of another kind cannot show them
        // again; a refusal that answers after a newer load or a switch leaves that newer state alone.
        if ((err instanceof HospitalAuthError || err instanceof HospitalUnavailableError) && current()) queryClient.setQueryData(["hospital", "overview"], null);
        throw err;
      }
    },
    enabled: ready,
    retry: false,
  });

  // A refused refetch must not leave the earlier figures on screen.
  const cached = overview.data;
  const blocked = import.meta.env.MODE !== "test" && cached && !(cached.source === "live" && cached.data.demo === false || cached.source === "inventory" && cached.data.pharmacy?.real_stock === true);
  const loaded = blocked || overview.error instanceof HospitalAuthError || overview.error instanceof HospitalUnavailableError ? undefined : overview.data ?? undefined;
  const source = loaded?.source;
  const activeLedger = loaded?.data.entities ? demoLedger ?? createSimLedger({ as_of: loaded.data.as_of, entities: loaded.data.entities }) : null;
  const data = loaded ? (loaded.source === "demo" && demoLedger ? applySimLedger(loaded.data, demoLedger) : loaded.data) : undefined;
  // The transport says which engine answered; only the server's own demo flag says its figures are real.
  const real = source === "live" && data?.demo === false;
  // Pharmacy stock can come from the organisation's real inventory while the rest of the book is seeded.
  const realStock = (source === "live" || source === "inventory") && data?.pharmacy?.real_stock === true;
  // The server says real_stock on every answer; an older one leaves it out, so its stock may be real.
  const maybeRealStock = source === "live" && !!data?.pharmacy && data.pharmacy.real_stock === undefined;
  // Open records, the ingest log and what-if forms belong to the source that produced them; a switch starts them over.
  const provenance = `${source}:${real}:${realStock}:${maybeRealStock}`;
  const guard = useRequestGuard(provenance);
  const [shownFor, setShownFor] = useState(provenance);
  if (shownFor !== provenance) {
    setShownFor(provenance);
    setDemoLedger(null);
    setIngestLog([]);
    setIngestError(null);
  }

  const ingestMutation = useMutation({
    mutationFn: async ({ draft, live, ledger, current }: IngestVars) => {
      // Resumed after a switch or a remount: the view it was made in is gone, so it is never sent.
      if (!current()) throw new Error("Submission outlived its view");
      if (!ledger) throw new Error("Hospital workspace not loaded");
      // Read only now: a send that waited while its draft changed or its editor went has nothing to send.
      const hl7 = draft();
      return hl7 === null ? null : ingestHis(live, hl7, ledger);
    },
    // The raw message can carry patient details: nothing keeps it once the server has answered.
    gcTime: 0,
    onMutate: () => setIngestError(null),
    onSuccess: (res, { current }) => {
      if (!res || !current()) return; // answered after a switch or a remount: it belongs to a view that is gone
      setIngestLog((prev) => [{ seq: (prev[0]?.seq ?? 0) + 1, source: res.source, data: res.data }, ...prev].slice(0, 6));
      if (res.source === "demo") {
        setDemoLedger(res.ledger);
      } else {
        void queryClient.invalidateQueries({ queryKey: ["hospital", "overview"] });
      }
    },
    onError: (err, { current }) => {
      if (!current()) return;
      setIngestError(pick(errorAdvice(err)));
      if (err instanceof HospitalIngestError && err.ledger) {
        setDemoLedger(err.ledger);
      }
    },
    onSettled: (): void => ingestMutation.reset(),
  });

  const head = (
    <header className="hx-head">
      <div>
        <h1 id="title-hospital" className="hx-title" data-testid="page-title">
          {tx("โรงพยาบาลและดูแลระยะยาว", "Hospital and long-stay care")}
        </h1>
        <p className="hx-lede">
          {tx(
            "กระทบยอดรายได้จาก HIS ค่าแพทย์ ภาษี คลังยา และงานดูแลระยะยาว",
            "HIS reconciliation, doctor fees, taxes, pharmacy stock and long-stay care.",
          )}
          {data ? tx(` ข้อมูล ณ ${fmtDate(data.as_of, th)}`, ` As of ${fmtDate(data.as_of, th)}.`) : null}
        </p>
      </div>
      <div className="hx-flags">
        <span
          className="cl-badge"
          data-testid="hospital-scope-guard"
          title={tx(
            "ไม่เก็บข้อมูลผู้ป่วย ไม่วินิจฉัยหรือคำนวณขนาดยา และไม่เก็บเลขบัตรชำระเงิน",
            "Stores no patient data, makes no diagnosis or dosing decisions, and holds no payment card numbers.",
          )}
        >
          <ShieldCheck size={14} aria-hidden />
          {tx("ERP หลังบ้าน ไม่ใช่ระบบคลินิก ไม่เก็บข้อมูลผู้ป่วย", "Back-office ERP, not a clinical system; no patient data")}
        </span>
        {source ? (
          <span className="cl-badge" data-testid="hospital-source" data-source={source}>
            {real ? <span className="cl-badge-dot" aria-hidden="true" /> : null}
            {real
              ? tx("ข้อมูลจริง", "Live data")
              : realStock
                ? tx("ข้อมูลสาธิต ยกเว้นคลังยา", "Demo data, except pharmacy stock")
                : maybeRealStock
                  ? tx("ข้อมูลสาธิต คลังยาอาจมาจากสต็อกจริง", "Demo data, pharmacy stock may be real")
                  : tx("ข้อมูลสาธิต", "Demo data")}
          </span>
        ) : null}
      </div>
    </header>
  );

  if (!loaded || !data) {
    return (
      <section className="hx-root" aria-labelledby="title-hospital">
        {head}
        {tab === "longstay" && <SaleDetail kind="longstay" />}
        {blocked || overview.isError ? (
          <div className="cl-card cl-row" role="alert" data-testid="hospital-error">
            <span>
              {overview.error instanceof HospitalAuthError
                ? tx("เซสชันหรือสิทธิ์ไม่ผ่าน จึงไม่แสดงข้อมูลโรงพยาบาล", "Your session or role was refused, so no hospital data is shown.")
                : t("loadFailed")}{" "}
              <span className="cl-page-sub">{pick(errorAdvice(overview.error))}</span>
            </span>
            <button type="button" className="cl-btn" onClick={() => void overview.refetch()}>
              {t("retry")}
            </button>
          </div>
        ) : (
          <p className="cl-page-sub" role="status">
            {t("loadingWorkspace")}
          </p>
        )}
      </section>
    );
  }

  const entities = data.entities ?? [];
  const activeEntity = entities.find((e) => e.id === SCOPE_ENTITY[scopeId]) ?? data.consolidated;
  const entityFilter = SCOPE_ENTITY[scopeId];
  const liveCmmsOps = erpCmms.data?.source === "live" ? erpCmms.data.data.operations : undefined;
  const liveCmmsAssets: BiomedAsset[] =
    source !== "demo" && canCmms && liveCmmsOps?.cmms_assets?.length
      ? liveCmmsOps.cmms_assets.map((eq) => {
          const openWos = (liveCmmsOps.cmms_work_orders ?? []).filter(
            (wo) => wo.asset_tag === eq.asset_tag && wo.status !== "COMPLETED",
          ).length;
          return {
            entity_id: "DGH9",
            asset_tag: eq.asset_tag,
            device: { th: eq.name_th || eq.name_en, en: eq.name_en || eq.name_th },
            cost_center: eq.department,
            status: eq.status === "DOWN" ? "DOWN" : "IN_SERVICE",
            pm_due_date: eq.next_pm_date,
            calibration_due_date: eq.calibration_expiry,
            open_work_orders: openWos,
            book_value_satang: 0,
          };
        })
      : [];
  if (loaded.source === "inventory") {
    return (
      <section className="hx-root" aria-labelledby="title-hospital">
        <h1 id="title-hospital" className="hx-title" data-testid="page-title">
          {tx("คลังยาและเครื่องมือแพทย์", "Pharmacy and medical equipment")}
        </h1>
        <div className="cl-row">
          <p role="status">{overview.isError ? t("loadFailed") : tx("แสดงเฉพาะข้อมูลคลังขององค์กร", "Showing organisation inventory only.")}</p>
          <button type="button" className="cl-btn" disabled={overview.isFetching} onClick={() => void overview.refetch()}>{t("refresh")}</button>
        </div>
        {TAB_IDS.includes("pharmacy") && realStock && data.pharmacy &&
          <PharmacyBiomedPanel pharmacy={data.pharmacy} assets={liveCmmsAssets} asOf={data.as_of} demoAssets={false} />}
      </section>
    );
  }
  const assets = (
    loaded.source === "demo" ? loaded.assets : liveCmmsAssets
  ).filter((a) => entityFilter === null || a.entity_id === entityFilter);
  const vatEntity = activeEntity?.mixed_vat ? activeEntity : entities.find((e) => e.mixed_vat !== undefined) ?? activeEntity;
  const whtTotal = sum((data.doctor_fees?.doctors ?? []).map((d) => d.wht_satang));

  const allTabs: Array<{ id: TabId; label: string; figure: string; unit: string; off?: boolean }> = [
    { id: "tieout", label: tx("กระทบยอด HIS กับ GL", "HIS to GL tie-out"), figure: activeEntity ? `฿${fmtMinor(activeEntity.tie_out.diff_satang)}` : "—", unit: tx("ส่วนต่าง", "variance"), off: activeEntity && (!activeEntity.tie_out.tied || activeEntity.tie_out.diff_satang !== 0) },
    { id: "df", label: tx("ค่าแพทย์และ 50 ทวิ", "Doctor fees and 50 Tawi"), figure: `฿${fmtMinor(whtTotal)}`, unit: tx("ภาษีหัก", "withheld") },
    { id: "vat", label: tx("VAT ผสมและกฎ 90%", "Mixed VAT and the 90% rule"), figure: vatEntity?.mixed_vat ? `${fmtMinor(vatEntity.mixed_vat.exempt_ratio_bps)}%` : "—", unit: tx("รายได้ยกเว้น", "exempt") },
    { id: "pharmacy", label: tx("คลังยาและเครื่องมือแพทย์", "Pharmacy and medical equipment"), figure: data.pharmacy ? String(alertCount(data.pharmacy)) : "—", unit: tx("เรื่องต้องจัดการ", "need action") },
    { id: "longstay", label: tx("ดูแลระยะยาวนำร่อง", "Long-stay care pilot"), figure: data.longstay?.occupancy_bps == null ? "—" : `${fmtMinor(occupancyBps(data.longstay))}%`, unit: tx("อัตราเข้าพัก", "occupancy") },
  ];
  const tabs = allTabs.filter((item) => TAB_IDS.includes(item.id));

  const onTabKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const i = TAB_IDS.indexOf(tab);
    const last = TAB_IDS.length - 1;
    const next = { ArrowRight: i === last ? 0 : i + 1, ArrowLeft: i === 0 ? last : i - 1, Home: 0, End: last }[e.key];
    if (next === undefined) return;
    e.preventDefault();
    setTab(TAB_IDS[next]);
    document.getElementById(`hx-tab-${TAB_IDS[next]}`)?.focus();
  };

  const panel = (id: TabId, node: ReactNode) => !TAB_IDS.includes(id) ? null : (
    <div role="tabpanel" id={`hx-panel-${id}`} aria-labelledby={`hx-tab-${id}`} hidden={tab !== id} tabIndex={0} className="hx-panel">
      {node}
    </div>
  );

  return (
    <section className="hx-root" aria-labelledby="title-hospital">
      {head}
      {tab === "longstay" && <SaleDetail kind="longstay" />}

      {overview.isError ? (
        <div className="cl-card cl-row" role="alert" data-testid="hospital-stale">
          <span>
            {tx("โหลดข้อมูลล่าสุดไม่สำเร็จ ตัวเลขด้านล่างมาจากการโหลดครั้งก่อน", "The latest refresh failed; the figures below are from the earlier load.")}{" "}
            <span className="cl-page-sub">{pick(errorAdvice(overview.error))}</span>
          </span>
          <button type="button" className="cl-btn" onClick={() => void overview.refetch()}>
            {t("retry")}
          </button>
        </div>
      ) : null}

      {source === "demo" ? (
        <p className="hx-notice" data-testid="hospital-demo-notice">
          {tx(
            "ยังไม่ได้เชื่อมระบบโรงพยาบาล หน้านี้จึงแสดงข้อมูลสาธิต ตัวเลขทั้งหมดเป็นตัวอย่างเพื่อการนำเสนอ ไม่ใช่ตัวเลขจริงขององค์กรใด",
            "The hospital service is not connected yet, so this page shows demo data. Every figure is illustrative, not any organisation's actual numbers.",
          )}
        </p>
      ) : !real ? (
        <p className="hx-notice" data-testid="hospital-seeded-notice">
          {realStock
            ? tx(
                "ระบบโรงพยาบาลเปิดอยู่ในโหมดสาธิต ตัวเลขโรงพยาบาลเป็นข้อมูลตัวอย่างที่ระบบเตรียมไว้ ไม่ใช่ตัวเลขจริงขององค์กรใด ยกเว้นคลังยาซึ่งมาจากสต็อกจริงขององค์กร",
                "The hospital service runs in demo mode, so its figures are seeded sample data, not any organisation's actual numbers, except pharmacy stock, which comes from the organisation's real inventory.",
              )
            : maybeRealStock
              ? tx(
                  "ระบบโรงพยาบาลเปิดอยู่ในโหมดสาธิต ตัวเลขโรงพยาบาลเป็นข้อมูลตัวอย่างที่ระบบเตรียมไว้ ไม่ใช่ตัวเลขจริงขององค์กรใด ยกเว้นคลังยาซึ่งอาจมาจากสต็อกจริงขององค์กร",
                  "The hospital service runs in demo mode, so its figures are seeded sample data, not any organisation's actual numbers, except pharmacy stock, which may come from the organisation's real inventory.",
                )
              : tx(
                "ระบบโรงพยาบาลเปิดอยู่ในโหมดสาธิต ตัวเลขทั้งหมดเป็นข้อมูลตัวอย่างที่ระบบเตรียมไว้ ไม่ใช่ตัวเลขจริงขององค์กรใด",
                "The hospital service runs in demo mode, so every figure is seeded sample data, not any organisation's actual numbers.",
              )}
        </p>
      ) : data.persistence === "memory" ? (
        <p className="hx-notice" data-testid="hospital-memory-notice">
          {tx(
            "ข้อมูลจริงที่ยังไม่ได้บันทึกถาวร: รายการที่ลงบัญชีจะหายไปเมื่อเริ่มระบบใหม่",
            "Live data not yet kept permanently: postings reset when the system restarts.",
          )}
        </p>
      ) : null}

      <div className="hx-row">
        <label className="hx-row">
          <span className="hx-note">{tx("มุมมองกิจการ", "Business view")}</span>
          <select
            className="cl-input"
            data-testid="hospital-scope"
            value={scopeId}
            onChange={(e) => {
              const id = e.target.value as ScopeId;
              setScopeId(id);
              if (id === "longstay" && TAB_IDS.includes("longstay")) setTab("longstay");
            }}
          >
            {SCOPE_IDS.filter((id) => id === "group" || entities.some((e) => e.id === SCOPE_ENTITY[id])).map((id) => (
              <option key={id} value={id}>
                {pick(SCOPE_LABEL[id])}
              </option>
            ))}
          </select>
        </label>
      </div>

      {activeEntity?.status === "PRE_OPENING" || activeEntity?.simulated ? (
        <p className="hx-notice">
          {tx(
            "โรงพยาบาลใหม่ยังไม่เปิดบริการ ตัวเลขในมุมมองนี้เป็นประมาณการสำหรับซ้อมใช้งานคู่ขนานก่อนเปิดไตรมาส 3 ปี 2570",
            "The new hospital is not open yet. Figures in this view are simulated pro-forma volumes for the parallel-run rehearsal before the Q3 2027 opening.",
          )}
        </p>
      ) : null}

      <div key={provenance}>
        <div className="hx-tabs" role="tablist" aria-label={tx("หมวดงานโรงพยาบาล", "Hospital work areas")} onKeyDown={onTabKey}>
          {tabs.map((item) => (
            <button
              key={item.id}
              type="button"
              role="tab"
              id={`hx-tab-${item.id}`}
              aria-selected={tab === item.id}
              aria-controls={`hx-panel-${item.id}`}
              tabIndex={tab === item.id ? 0 : -1}
              className="hx-tab"
              onClick={() => setTab(item.id)}
            >
              <span className="hx-tab-label">{item.label}</span>
              <span className={`hx-tab-figure tabular-nums${item.off ? " is-off" : ""}`}>
                {item.figure}
                <small>{item.unit}</small>
              </span>
            </button>
          ))}
        </div>

        {panel(
          "tieout",
          activeEntity && <TieOutPanel
            key={scopeId}
            entity={activeEntity}
            entities={scopeId === "group" ? entities : []}
            samples={loaded.messages}
            asOf={data.as_of}
            loadedSample={() => {
              const now = queryClient.getQueryData<Awaited<ReturnType<typeof loadOverview>> | null>(["hospital", "overview"]);
              return now && now.source !== "inventory" ? now.messages : null;
            }}
            log={ingestLog}
            onIngest={access.can("hospital_finance", "create") ? (draft) =>
              ingestMutation
                .mutateAsync({ draft, live: source === "live", ledger: activeLedger, current: guard.begin() })
                // onError already shows the advice; the panel only needs to know of a refusal.
                .then(() => undefined, (err) => (err instanceof HospitalAuthError ? "refused" as const : undefined))
              : undefined}
            isPending={ingestMutation.isPending}
            error={ingestError}
          />,
        )}
        {panel("df", <div className="hx-stack">
          <DoctorFeePanel df={data.doctor_fees} period={data.as_of.slice(0, 7)} source={loaded.source} />
          {source === "live" ? <DoctorFeeStatementForm overview={data} /> : null}
        </div>)}
        {panel("vat", <div className="hx-stack">
          <MixedVatPanel entity={activeEntity} entities={entities} asOf={data.as_of} source={loaded.source} />
          {source === "live" ? <VATPeriodForm overview={data} /> : null}
        </div>)}
        {panel("pharmacy", <div className="hx-stack">
          {!real && realStock ? (
            <p className="hx-notice" data-testid="pharmacy-real-stock">
              {tx("สต็อกยาจากคลังสินค้าจริงขององค์กร ไม่ใช่ข้อมูลสาธิต", "Pharmacy stock from the organisation's real inventory, not demo data.")}
            </p>
          ) : !real && maybeRealStock ? (
            <p className="hx-notice" data-testid="pharmacy-real-stock">
              {tx("สต็อกยาอาจมาจากคลังสินค้าจริงขององค์กร", "Pharmacy stock may come from the organisation's real inventory.")}
            </p>
          ) : null}
          {data.pharmacy && <PharmacyBiomedPanel pharmacy={data.pharmacy} assets={assets} asOf={data.as_of} demoAssets={source === "demo"} />}
          {source === "live" ? <PharmacyDispenseForm overview={data} /> : null}
        </div>)}
        {panel(
          "longstay",
          <div className="hx-stack"><LongstayPanel
            longstay={data.longstay}
            jumps={
              <>
                {access.canPath("/finance") ? (
                  <Link to="/finance" className="cl-btn" data-testid="jump-ledger">
                    <Wallet size={15} aria-hidden />
                    {tx("เปิดสมุดบัญชี", "Open the ledger")}
                  </Link>
                ) : null}
                {access.canPath("/warehouse") ? (
                  <Link to="/warehouse" className="cl-btn" data-testid="jump-warehouse">
                    <Warehouse size={15} aria-hidden />
                    {tx("เปิดคลังสินค้า", "Open the warehouse")}
                  </Link>
                ) : null}
              </>
            }
          />
          {source === "live" ? <LongstayWorkflowForms overview={data} /> : null}
          </div>,
        )}
      </div>
    </section>
  );
}

export default HospitalPage;
