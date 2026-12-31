import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { Can } from "../../components/AuthGate";
import { useToast } from "../../components/ToastProvider";
import { fetchJSON, writeErrorKey } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { SharedDomainPage } from "../SharedDomainPage";
import OrgDiagram from "./OrgDiagram";

export function OrgChartPage() {
  const { t, locale } = useI18n();
  const th = locale === "th";
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const [name, setName] = useState("");
  const [confirming, setConfirming] = useState("");
  const unitName = name.trim();
  const mutationKey = ["org-chart", "create"];
  const staffValue = (value: unknown) => String(value ?? "").trim() || (th ? "ไม่ระบุ" : "Not listed");

  const createUnit = useMutation({
    mutationKey,
    mutationFn: (unit: string) =>
      fetchJSON<{ item: Record<string, unknown> }>("/api/v2/ops/org-chart", {
        method: "POST",
        body: JSON.stringify({ name: unit }),
      }),
    // A create is not idempotent: never resend it on its own.
    retry: false,
    onSuccess: (_, created) => {
      setName((current) => current.trim() === created ? "" : current);
      pushToast(t("savedSuccess"), "success");
      void queryClient.invalidateQueries({ queryKey: ["module", "/api/v2/ops/org-chart"] });
    },
  });

  // A second event can arrive before React renders the pending state.
  const creating = () => createUnit.isPending || queryClient.isMutating({ mutationKey }) > 0;
  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (!unitName || creating()) return;
    setConfirming(unitName);
  };

  return (
    <SharedDomainPage
      routeKey="org-chart"
      endpoint="/api/v2/ops/org-chart"
      columns={[
        {
          key: "name",
          label: "Org Unit",
          render: (row) => String((locale === "th" && row.name_th) || row.name || ""),
        },
        { key: "manager_name", label: "Manager", render: (row) => staffValue(row.manager_name) },
        { key: "headcount", label: "Headcount", render: (row) => staffValue(row.headcount) },
      ]}
    >
      <Can module="organization" action="create">
      {/* overflowWrap: the confirmation echoes the typed name; an unbroken one must wrap, not widen the page. */}
      <form className="cl-card cl-row" style={{ marginTop: 12, overflowWrap: "anywhere" }} onSubmit={handleSubmit}>
        <label htmlFor="org-unit-name">{th ? "ชื่อหน่วยงาน" : "Unit name"}</label>
        <input
          id="org-unit-name"
          name="name"
          required
          aria-describedby={!unitName ? "org-unit-name-help" : undefined}
          aria-invalid={name !== "" && !unitName}
          className="cl-input"
          placeholder={t("orgUnitPlaceholder")}
          value={name}
          onChange={(e) => {
            setName(e.target.value);
            setConfirming("");
          }}
        />
        <button type="submit" className="cl-btn cl-btn-primary" disabled={!unitName || createUnit.isPending}>
          {t("addOrgUnit")}
        </button>
        {!unitName && (
          <span id="org-unit-name-help" className="cl-page-sub">
            {th ? "กรอกชื่อหน่วยงานก่อนเพิ่ม เว้นวรรคอย่างเดียวไม่ได้" : "Enter a unit name. Spaces alone aren't enough."}
          </span>
        )}
        {confirming ? (
          <div className="cl-row" role="group" aria-label={th ? "ยืนยันการสร้างหน่วยงาน" : "Confirm new unit"}>
            <span>{th ? `สร้างหน่วยงาน “${confirming}”?` : `Create unit “${confirming}”?`}</span>
            <button
              type="button"
              className="cl-btn cl-btn-primary"
              autoFocus
              disabled={createUnit.isPending}
              onClick={() => {
                if (confirming !== unitName || creating()) return;
                setConfirming("");
                createUnit.mutate(confirming);
              }}
            >
              {th ? "ยืนยันสร้าง" : "Create"}
            </button>
            <button type="button" className="cl-btn" onClick={() => setConfirming("")}>
              {th ? "ยกเลิก" : "Cancel"}
            </button>
          </div>
        ) : null}
        {createUnit.isError ? (
          <span className="cl-page-sub" role="alert">
            {t(writeErrorKey(createUnit.error))}
          </span>
        ) : null}
      </form>
      </Can>
      <OrgDiagram />
    </SharedDomainPage>
  );
}
