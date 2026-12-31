import { X } from "lucide-react";
import { lazy, Suspense, useEffect, useId, useLayoutEffect, useRef } from "react";
import { useI18n } from "../../lib/i18n";
import type { StaffTask } from "./staffTask";
import "./staffTaskDialog.css";

const NoteForm = lazy(() => import("../../routes/workspace").then(m => ({ default: m.NoteForm })));
const MyWork = lazy(() => import("../../routes/workflow/MyWork"));
const Today = lazy(() => import("../../routes/workflow/Today"));
const SelfService = lazy(() => import("../../routes/self-service"));

export function StaffTaskDialog({ task, draft, onClose }: { task: StaffTask; draft?: string; onClose: () => void }) {
  const { locale, routeTitle, t } = useI18n();
  const th = locale === "th";
  const title = {
    start: th ? "เริ่มเคส" : "Start a case",
    note: th ? "บันทึกงาน" : "New note",
    work: routeTitle("my-work"),
    handoff: th ? "ส่งต่องาน" : "Hand over work",
    today: routeTitle("today"),
    leave: th ? "ขอลา" : "Request leave",
    overtime: th ? "ขอโอที" : "Request overtime",
    expense: th ? "ขอเบิกค่าใช้จ่าย" : "Claim an expense",
    requests: th ? "คำขอของฉัน" : "My requests",
  }[task];
  const heading = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const element = dialog.current;
    if (element && !element.open) element.showModal?.();
    return () => { if (element?.open) element.close(); };
  }, []);
  useEffect(() => {
    function back(event: Event) {
      if (!dialog.current || event.defaultPrevented) return;
      event.preventDefault();
      onClose();
    }
    window.addEventListener("obserp:native-back", back, { capture: true });
    return () => window.removeEventListener("obserp:native-back", back, { capture: true });
  }, [onClose]);

  return (
    <dialog ref={dialog} className="cl-staff-task" aria-labelledby={heading} data-testid="staff-task-dialog" data-task={task}
      onClose={e => { if (!e.currentTarget.open) onClose(); }}
      onKeyDown={e => e.stopPropagation()}>
      <header>
        <strong id={heading}>{title}</strong>
        <button type="button" className="cl-btn" data-testid="staff-task-close" aria-label={th ? "ปิด" : "Close"} onClick={onClose}>
          <X size={20} aria-hidden />
        </button>
      </header>
      <div key={task} className="cl-staff-task-body" tabIndex={0} role="region" aria-labelledby={heading}>
        {task === "handoff" && <p className="mt-0">{th
          ? "เลือกงานแล้วกด “ส่งต่อ” ตรวจชื่อผู้รับก่อนกด เพราะเมื่อกดชื่อแล้วงานจะย้ายทันที"
          : "Choose “Hand over” on the task. Check the recipient’s name before selecting it. The task transfers immediately."}</p>}
        <Suspense fallback={<p role="status">{t("loadingWorkspace")}</p>}>
          {task === "work" || task === "handoff" || task === "start" ? <MyWork startOpen={task === "start"} />
            : task === "note" ? <NoteForm initialTitle={draft} />
            : task === "today" ? <Today />
            : <SelfService chatTask={task === "overtime" ? "ot" : task} />}
        </Suspense>
      </div>
    </dialog>
  );
}
