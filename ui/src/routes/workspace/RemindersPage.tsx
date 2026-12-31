import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Bell } from "lucide-react";
import { useAccess, useAuthSession } from "../../components/AuthGate";
import { useI18n } from "../../lib/i18n";
import { formatDateValue } from "../../lib/labels";
import { REMINDER_STATUS_TH, cancelReminder, listReminders, reminderKeys, type ReminderStatus } from "../../lib/reminders";

const STATUS_EN: Record<ReminderStatus, string> = {
  pending: "Pending",
  sent: "Sent",
  missed: "Sent late (over 2 minutes)",
  not_sent: "Not sent",
  cancelled: "Cancelled",
};
const STATUS_TH = { ...REMINDER_STATUS_TH, missed: "เตือนช้ากว่าเวลาที่ตั้งไว้เกิน 2 นาที" };

/** The caller's reminders, newest first: what, when, what happened, and a cancel for upcoming ones. */
export default function RemindersPage() {
  const { routeTitle, locale } = useI18n();
  const th = locale === "th";
  const status = th ? STATUS_TH : STATUS_EN;
  const { ready, session } = useAuthSession();
  const access = useAccess();
  const queryClient = useQueryClient();
  const keys = reminderKeys(session);
  const list = useQuery({ queryKey: keys.list, queryFn: listReminders, enabled: ready, refetchOnWindowFocus: true });
  const cancel = useMutation({
    mutationFn: cancelReminder,
    onMutate: () => keys,
    onSuccess: (_, _id, owner) => void queryClient.invalidateQueries({ queryKey: owner.hub, exact: true }),
    onSettled: (_, _error, _id, owner) => {
      if (owner) void queryClient.invalidateQueries({ queryKey: owner.list, exact: true });
    },
  });
  const items = list.data ?? [];
  const pending = items.filter((r) => r.status === "pending").length;
  return (
    <section className="cl-card" aria-labelledby="reminders-title">
      <h1 id="reminders-title" className="cl-page-title flex items-center gap-2" data-testid="page-title">
        <Bell size={18} className="shrink-0" aria-hidden /> {routeTitle("reminders")}
      </h1>
      <p className="cl-page-sub">
        {th
          ? "หน้านี้แสดงการเตือนของคุณในพื้นที่ทำงานนี้สูงสุด 200 รายการ เรียงจากเวลาเตือนล่าสุด ทางลัดนับเฉพาะรายการที่รอเตือนในหน้านี้ การเตือนในแชททีมแยกต่างหาก"
          : "Your list shows up to 200 reminders in this workspace, latest reminder time first. The shortcut counts only pending items on this list. Team chat reminders are separate."}
      </p>
      <p className="cl-page-sub">{th ? "แจ้งเตือนในแอป · เวลาไทย" : "Delivery is in-app · Bangkok time"}</p>
      {ready && access.can("assistant") && access.canPath("/ai") ? (
        <div className="mt-3 flex flex-wrap items-center gap-2">
          <Link className="cl-btn" to="/ai">{th ? "เปิดแชท AI เพื่อขอให้เตือน" : "Ask for a reminder in AI chat"}</Link>
          <span className="cl-page-sub">
            {th ? "บอกเรื่องและเวลา แล้วยืนยันข้อเสนอเพื่อบันทึก" : "Say what and when, then confirm the proposal to save it."}
          </span>
        </div>
      ) : null}
      {list.isPending ? <p className="cl-page-sub" role="status">{th ? "กำลังโหลดการเตือน…" : "Loading reminders…"}</p> : null}
      {list.error ? (
        <p className="cl-auth-alert" role="alert">
          {th ? "โหลดรายการเตือนไม่ได้ ลองใหม่อีกครั้ง" : "Could not load reminders. Try again."}
        </p>
      ) : null}
      {cancel.error ? (
        <p className="cl-auth-alert" role="alert">
          {th ? "ยกเลิกไม่สำเร็จ ลองใหม่อีกครั้ง" : "Could not cancel the reminder. Try again."}
        </p>
      ) : null}
      {list.isSuccess ? (
        <p className="mt-3" role="status">
          {items.length === 0
            ? (th ? "ยังไม่มีการเตือน" : "No reminders yet.")
            : (th ? `รอเตือน ${pending} รายการ` : `${pending} pending`)}
        </p>
      ) : null}
      <ul className="mt-3 list-none space-y-2 p-0" data-testid="reminders-list">
        {items.map((r) => (
          <li
            key={r.id}
            className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[var(--border)] p-3"
            data-testid={`reminder-${r.id}`}
            data-status={r.status}
          >
            <span className="min-w-0 flex-1 break-words">
              <strong>{r.text}</strong> · {formatDateValue(r.remind_at, locale)} · {status[r.status] ?? r.status}
            </span>
            {r.status === "pending" ? (
              <button
                type="button"
                className="cl-btn"
                disabled={cancel.isPending}
                onClick={() => cancel.mutate(r.id)}
                aria-label={th ? `ยกเลิกการเตือน ${r.text}` : `Cancel reminder ${r.text}`}
              >
                {th ? "ยกเลิก" : "Cancel"}
              </button>
            ) : null}
          </li>
        ))}
      </ul>
    </section>
  );
}
