import { X } from "lucide-react";
import { useEffect, useId, useRef, useState, type KeyboardEvent, type MouseEvent, type ReactNode } from "react";
import { useI18n } from "../lib/i18n";

export interface RecordField {
  label: string;
  value: ReactNode;
}

type Row = Record<string, unknown>;

/** A click on a control inside a row stays that control's own. */
export const opensRecord = (target: { closest(selector: string): unknown }) =>
  !target.closest("a, button, input, select, textarea, label, summary, [role=menu], [role=menuitem]");

export function RecordView({ fields, heading, onClose }: { fields: RecordField[]; heading?: string; onClose: () => void }) {
  const th = useI18n().locale === "th";
  const headingId = useId();
  const ref = useRef<HTMLDialogElement>(null);
  const cleanupClose = useRef(false);
  useEffect(() => {
    const el = ref.current;
    cleanupClose.current = false;
    if (el && !el.open) el.showModal?.();
    return () => {
      if (el?.open) {
        cleanupClose.current = true;
        el.close?.();
      }
    };
  }, []);
  return (
    <dialog
      ref={ref}
      className="cl-card cl-record"
      data-testid="record-view"
      aria-label={heading}
      aria-labelledby={heading ? headingId : undefined}
      onClose={(e) => {
        if (!cleanupClose.current && !e.currentTarget.open) onClose();
      }}
      onClick={(e) => { if (e.target === e.currentTarget) ref.current?.close?.(); }}
    >
      <form method="dialog" className="sticky top-0 z-10 flex justify-end bg-[var(--card)] pb-1">
        {heading ? <h2 id={headingId} className="mr-auto self-center pr-2 font-semibold">{heading}</h2> : null}
        <button
          type="submit"
          onKeyDown={e => {
            if (e.key !== "Tab" || e.altKey || e.ctrlKey || e.metaKey) return;
            // In a read-only record, Tab can otherwise move to an invisible browser control.
            const fields = ref.current?.querySelector("dl");
            if (fields && !fields.querySelector("a[href], button, input, select, textarea, summary, [tabindex], [contenteditable]")) {
              e.preventDefault();
            }
          }}
          className="cl-btn justify-center p-0"
          style={{ minWidth: 44, minHeight: 44 }}
          aria-label={th ? "ปิด" : "Close"}
        >
          <X size={18} aria-hidden />
        </button>
      </form>
      <dl>{fields.map((f) => <div key={f.label}><dt>{f.label}</dt><dd>{f.value}</dd></div>)}</dl>
    </dialog>
  );
}

/**
 * Table rows that open their record by click or Enter.
 * shortcut: the view shows the list's own fields; pass `onOpen` once a record has a screen of its own.
 */
export function useRecordView<T = Row>(fieldsOf: (row: T) => RecordField[], onOpen?: (row: T) => void, heading?: string) {
  const [shown, setShown] = useState<T | null>(null);
  const open = onOpen ?? setShown;
  return {
    rowProps: (row: T) => ({
      "data-opens": true,
      tabIndex: 0,
      onClick: (e: MouseEvent) => { if (opensRecord(e.target as Element)) open(row); },
      // preventDefault: the dialog takes focus at once, and the same Enter would press its close button.
      onKeyDown: (e: KeyboardEvent) => { if (e.key === "Enter" && e.target === e.currentTarget) { e.preventDefault(); open(row); } },
    }),
    view: shown ? <RecordView fields={fieldsOf(shown)} heading={heading} onClose={() => setShown(null)} /> : null,
  };
}
