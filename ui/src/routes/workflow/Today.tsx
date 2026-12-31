import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { AlertTriangle, ClipboardCheck, UserRoundX } from "lucide-react";
import { useAccess, useAuthSession } from "../../components/AuthGate";
import { useWorkDenied } from "./MyWorkParts";
import { useI18n } from "../../lib/i18n";
import { branchCodeLabel } from "../../lib/labels";
import { clock, duration, fetchToday, type TodaySite, type TodayWorkflow } from "../../lib/workflow";
import { workScope } from "./useMyWork";

/** What the people who lead look at first: open cases, where they wait, and what is late. Never a case number or a name. */
export default function TodayPage() {
  const { ready, session } = useAuthSession();
  const access = useAccess();
  const { locale, routeTitle } = useI18n();
  const th = locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const allowed = ready && !!session && access.canPath("/today");
  const today = useQuery({
    queryKey: ["workflow", "today", session ? workScope(session) : ""],
    queryFn: ({ signal }) => fetchToday(signal),
    enabled: allowed,
    networkMode: "always", retry: false, staleTime: 0, gcTime: 0,
    refetchInterval: 60_000, refetchOnWindowFocus: "always", refetchOnReconnect: "always",
  });
  const denied = useWorkDenied(today);
  if (!allowed) return null;
  const data = denied ? undefined : today.data;
  const at = new Date(today.dataUpdatedAt || 0).toISOString();
  const again = <button type="button" className="cl-btn" onClick={() => void today.refetch()}>{tx("ลองใหม่", "Try again")}</button>;

  return (
    <section className="mx-auto w-full max-w-2xl min-w-0 grid gap-3" aria-labelledby="today-title">
      <div className="cl-page-head">
        <h1 id="today-title" className="cl-page-title" data-testid="page-title">{routeTitle("today")}</h1>
      </div>
      {data && today.isError && (
        <div className="cl-auth-alert cl-row justify-between" role="status">
          <span>{tx(`ตัวเลขนี้อาจไม่ใช่ล่าสุด ข้อมูลเมื่อ ${clock(at, at, th)}`, `These figures may be out of date. Last updated ${clock(at, at, th)}.`)}</span>
          {again}
        </div>
      )}
      {denied ? <p role="alert">{tx("คุณไม่มีสิทธิ์ดูหน้านี้", "You cannot see this page.")}</p>
        : !data ? (today.isError
          ? <div className="cl-card cl-row" role="alert"><span>{tx("โหลดตัวเลขวันนี้ไม่ได้", "Could not load today's figures.")}</span>{again}</div>
          : <p role="status" className="cl-page-sub">{tx("กำลังโหลด…", "Loading…")}</p>)
        : (
          <>
            {data.approvals_waiting ? (
              <Link to="/my-work" className="cl-btn cl-btn-primary min-h-[52px]! w-full! justify-center! whitespace-normal!">
                <ClipboardCheck size={18} aria-hidden />
                {tx(`ใบเบิก ${data.approvals_waiting} ใบรอคุณตัดสิน`,
                  data.approvals_waiting === 1 ? "1 expense claim waits for your decision" : `${data.approvals_waiting} expense claims wait for your decision`)}
              </Link>
            ) : <p className="m-0">{tx("ไม่มีใบเบิกรอคุณตัดสิน", "No expense claims wait for your decision.")}</p>}
            {data.workflows.map((w) => <WorkflowCard key={w.key} workflow={w} />)}
            {!today.isError && <p className="cl-page-sub">{tx("อัปเดต", "Updated")} {clock(at, at, th)}</p>}
          </>
        )}
    </section>
  );
}

function WorkflowCard({ workflow: w }: { workflow: TodayWorkflow }) {
  const { locale } = useI18n();
  const th = locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const name = (s: TodaySite) => s.name || (s.site_code ? branchCodeLabel(s.site_code, locale) : tx("ที่ทำงานนี้", "this workplace"));
  const names = (sites: TodaySite[]) => sites.map(name).join(", ");
  const busy = w.sites.filter((s) => s.cases_open);
  const quiet = w.sites.filter((s) => !s.cases_open && s.in_use);
  const unused = w.sites.filter((s) => !s.cases_open && !s.in_use);
  const late = (minutes: number | null) => minutes === null ? "" : tx(`ช้าที่สุด ${duration(minutes, th)}`, `the longest by ${duration(minutes, th)}`);

  return (
    <section className="cl-card min-w-0 grid gap-3" aria-labelledby={`today-${w.key}`} data-testid={`today-${w.key}`}>
      <h2 id={`today-${w.key}`} className="m-0 text-lg font-bold [overflow-wrap:anywhere]">{th ? w.name_th : w.name_en}</h2>
      {w.status === "not_in_use" ? (
        <p className="m-0">{tx("ยังไม่ได้เปิดใช้ จึงยังไม่มีตัวเลข", "Not in use yet, so there are no figures.")}</p>
      ) : !w.sites.length ? (
        <p className="m-0">{tx("ยังไม่ได้กำหนดสาขาให้คุณ แจ้งผู้ดูแลระบบ", "No branch is set for you. Ask an administrator.")}</p>
      ) : (
        <>
          {w.status === "paused" && (
            <p className="m-0">{tx("หยุดใช้ชั่วคราว ตอนนี้ไม่มีการเตือนเมื่องานช้า", "Paused. While it is paused, nobody is alerted about late work.")}</p>
          )}
          {(busy.length > 0 || quiet.length > 0) && (
            <p className="m-0 flex flex-wrap items-baseline gap-x-4 gap-y-1">
              <strong className="text-2xl">{tx(`เปิดอยู่ ${w.cases_open} เคส`, `${w.cases_open} open`)}</strong>
              {w.cases_late ? (
                <span>
                  <strong className="text-2xl text-[var(--danger)]">{tx(`ช้า ${w.cases_late} เคส`, `${w.cases_late} late`)}</strong>{" "}
                  {late(w.late_minutes)}
                </span>
              ) : w.cases_open ? <span>{tx("ไม่มีเคสช้า", "None late")}</span> : null}
            </p>
          )}
          {busy.map((s) => (
            <details key={s.site_code} open={s.cases_late > 0 || busy.length === 1 || s.steps.some(t => t.problem || t.no_one)} className="min-w-0 border-t border-[var(--border)] pt-2">
              <summary className="min-h-[44px] cursor-pointer py-2">
                <strong className="[overflow-wrap:anywhere]">{name(s)}</strong>{" · "}
                {tx(`เปิดอยู่ ${s.cases_open}`, `${s.cases_open} open`)}
                {s.cases_late ? <span className="font-semibold text-[var(--danger)]">{" · "}{tx(`ช้า ${s.cases_late}`, `${s.cases_late} late`)}</span> : null}
              </summary>
              {s.steps.reduce((n, t) => n + t.open, 0) > s.cases_open && (
                <p className="cl-page-sub mb-2">{tx("หนึ่งเคสอาจรอหลายทีม", "One case can wait for several teams.")}</p>
              )}
              <ul className="m-0 grid list-none gap-3 p-0 pb-1" aria-label={tx(`งานที่รอที่ ${name(s)}`, `Where cases wait at ${name(s)}`)}>
                {s.steps.map((t) => (
                  <li key={`${t.key}/${t.role_key}`} className="grid gap-1">
                    <span className="flex justify-between gap-3">
                      <span className="font-semibold [overflow-wrap:anywhere]">{th ? t.name_th : t.name_en}</span>
                      <span className="shrink-0">{tx(`${t.open} เคส`, t.open === 1 ? "1 case" : `${t.open} cases`)}</span>
                    </span>
                    {(th ? t.role_th : t.role_en) && <span className="cl-page-sub">{tx(`รอ${t.role_th}`, `Waiting for ${t.role_en}`)}</span>}
                    <span className="flex flex-wrap gap-x-4">
                      <span className={t.queued ? "font-semibold" : "cl-page-sub"}>{tx(`ยังไม่มีคนรับ ${t.queued} งาน`, `${t.queued} unassigned`)}</span>
                      <span>{tx(`รับแล้ว ${t.open - t.queued} งาน`, `${t.open - t.queued} taken`)}</span>
                    </span>
                    {t.late > 0 && (
                      <span className="flex items-start gap-1 text-[var(--danger)]"><AlertTriangle size={16} aria-hidden className="mt-1 shrink-0" />
                        <span>{tx(`ช้า ${t.late} เคส`, `${t.late} late`)}, {late(t.late_minutes)}</span></span>
                    )}
                    {t.no_one > 0 && (
                      <span className="flex items-start gap-1"><UserRoundX size={16} aria-hidden className="mt-1 shrink-0" />
                        <span>{tx(`ไม่มีคนรับได้ ${t.no_one} เคส`, `No one can take ${t.no_one}`)}</span></span>
                    )}
                    {t.problem > 0 && (
                      <span className="flex items-start gap-1"><AlertTriangle size={16} aria-hidden className="mt-1 shrink-0" />
                        <span>{tx(`ติดปัญหา ${t.problem} เคส`, `${t.problem} with a problem`)}</span></span>
                    )}
                  </li>
                ))}
              </ul>
            </details>
          ))}
          {quiet.length > 0 && <p className="m-0 [overflow-wrap:anywhere]">{tx("ไม่มีเคสเปิดอยู่: ", "No open cases: ")}{names(quiet)}</p>}
          {unused.length > 0 && <p className="m-0 [overflow-wrap:anywhere]">{tx("ยังไม่เริ่มใช้ที่นี่: ", "Not used here yet: ")}{names(unused)}</p>}
        </>
      )}
    </section>
  );
}
