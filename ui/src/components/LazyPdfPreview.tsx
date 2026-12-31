import { useLayoutEffect, useRef } from "react";
import { useI18n } from "../lib/i18n";
import { ShellPortal } from "./Portal";

export interface LazyPdfPreviewProps {
  title: string;
  docNo: string;
  source?: React.ReactNode;
  subtotalBaht: string | null;
  vatBaht: string | null;
  whtBaht: string | null;
  netBaht: string | null;
  onClose: () => void;
}

export default function LazyPdfPreview({
  title,
  docNo,
  source,
  subtotalBaht,
  vatBaht,
  whtBaht,
  netBaht,
  onClose,
}: LazyPdfPreviewProps) {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const dialog = useRef<HTMLDialogElement>(null);
  const close = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    const el = dialog.current;
    const opener = document.activeElement;
    el?.showModal?.();
    close.current?.focus();
    return () => {
      el?.close?.();
      if (opener instanceof HTMLElement) opener.focus();
    };
  }, []);
  const money = (value: string | null) => value === null ? "—" : `฿${value}`;
  return (
    <ShellPortal>
      <dialog
        ref={dialog}
        className="cl-modal cl-record [overflow-wrap:anywhere]"
        role="dialog"
        aria-modal="true"
        aria-label={`${title} · ${docNo}`}
        data-testid="pdf-preview-modal"
        onCancel={(e) => { e.preventDefault(); onClose(); }}
        onClick={(e) => {
          if (e.target !== e.currentTarget) return;
          const rect = e.currentTarget.getBoundingClientRect?.();
          if (!rect || e.clientX < rect.left || e.clientX >= rect.right || e.clientY < rect.top || e.clientY >= rect.bottom) onClose();
        }}
      >
        <div className="cl-page-head" style={{ marginBottom: 12 }}>
          <div>
            <strong>{title}</strong>
            <div className="cl-page-sub tabular-nums">{docNo}</div>
          </div>
          <button ref={close} type="button" className="cl-btn" onClick={onClose}>
            {th ? "ปิด" : "Close"}
          </button>
        </div>
        {source}
        <table className="cl-table table-fixed">
          <tbody>
            <tr>
              <th scope="row">{th ? "ยอดก่อนภาษี" : "Subtotal"}</th>
              <td className="tabular-nums whitespace-normal!">{money(subtotalBaht)}</td>
            </tr>
            <tr>
              <th scope="row">{th ? "ภาษีมูลค่าเพิ่ม" : "VAT"}</th>
              <td className="tabular-nums whitespace-normal!">{money(vatBaht)}</td>
            </tr>
            <tr>
              <th scope="row">{th ? "ภาษีหัก ณ ที่จ่าย" : "Withholding tax (WHT)"}</th>
              <td className="tabular-nums whitespace-normal!">{money(whtBaht)}</td>
            </tr>
            <tr>
              <th scope="row">{th ? "ยอดสุทธิ" : "Net amount"}</th>
              <td className="tabular-nums whitespace-normal!">
                <strong>{money(netBaht)}</strong>
              </td>
            </tr>
          </tbody>
        </table>
        <p className="cl-page-sub mt-3">{t("serverTaxNote")}</p>
      </dialog>
    </ShellPortal>
  );
}
