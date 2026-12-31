import type { SeenBefore } from "../lib/expenseClaim";
import { useI18n } from "../lib/i18n";

/** A warning, never a block: honest repeats exist. The sender is not told whose the other claim is. */
export function RepeatReceipt({ seen, deciding = false }: { seen: SeenBefore; deciding?: boolean }) {
  const th = useI18n().locale === "th";
  if (!seen.seen) return null;
  const numbers = seen.numbers.join(", ");
  return (
    <div role="alert" className="cl-auth-alert m-0 text-[length:var(--fs-body)]! [overflow-wrap:anywhere]" data-testid="repeat-receipt">
      <strong className="block">{seen.same_picture
        ? (th ? "รูปใบเสร็จนี้เคยเบิกแล้ว" : "This receipt photo was already claimed")
        : (th ? "ใบเสร็จนี้อาจเคยเบิกแล้ว" : "This receipt may already have been claimed")}</strong>
      {deciding
        ? (th ? `ตรงกับใบเบิก ${numbers} ตรวจให้แน่ใจก่อนอนุมัติ` : `It matches ${numbers}. Check before you approve.`)
        : numbers ? (th ? `ตรงกับใบเบิก ${numbers} ของคุณ ถ้าไม่ใช่ใบเดียวกัน ส่งต่อได้` : `It matches your claim ${numbers}. If it is a different receipt, you can still send it.`)
        : (th ? "มีคนอื่นเบิกใบเสร็จที่เหมือนกัน ถ้าไม่ใช่ใบเดียวกัน ส่งต่อได้" : "Someone else claimed one like it. If it is a different receipt, you can still send it.")}
    </div>
  );
}
