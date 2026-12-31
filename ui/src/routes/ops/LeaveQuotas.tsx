import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { useAuthSession } from "../../components/AuthGate";
import { fetchJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { valueLabel } from "../../lib/labels";

interface Person {
  id: string; name: string; branch: string | null;
  /** Someone can decide this person's requests. */
  approver: boolean;
  quota_days: number | null;
  /** Approved and still waiting. */
  used_days: number;
  /** Accrued or carried over, on top of the quota. */
  extra_days: number;
  previous_days: number | null;
  /** The viewer, who may not set their own days. */
  own: boolean;
}
interface QuotaList {
  year: number; years: { year: number; missing: number }[]; people: Person[];
  types: { name: string; quota_days: number | null }[]; can_set_types: boolean;
}
type Grant = { person: Person; days: number };
type Change = { year: number; grants: Grant[] } | { name: string; days?: number };

const ENDPOINT = "/api/v2/ops/hr/leave-quotas";
const load = async (path: string, init: RequestInit) => {
  const list = await fetchJSON<QuotaList>(path, init);
  if (!Array.isArray(list?.people) || !Array.isArray(list.years) || !Array.isArray(list.types)) throw new Error("Invalid leave day list");
  return list;
};
const wholeDays = (raw: string) => (/^\d{1,3}$/.test(raw.trim()) && Number(raw) <= 366 ? Number(raw) : null);

/** Each person's annual leave days for this year and the next, and the other kinds of leave. The server lists people without days first. */
export default function LeaveQuotas({ settingsKey }: { settingsKey: string[] }) {
  const { locale } = useI18n();
  const th = locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const { ready } = useAuthSession();
  const queryClient = useQueryClient();
  const ids = useId();
  const [linked] = useState(() => window.location.hash === "#leave-quotas"); // opened from "no leave days are set"
  const [year, setYear] = useState<number>();
  const [find, setFind] = useState("");
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const [days, setDays] = useState("");
  const [review, setReview] = useState(false);
  const [kind, setKind] = useState({ name: "", days: "" });
  const queryKey = [...settingsKey, "leave-quotas"];
  const query = useQuery({
    queryKey: [...queryKey, year], enabled: ready, retry: false, networkMode: "always", staleTime: 0, gcTime: 0,
    queryFn: ({ signal }) => load(year ? `${ENDPOINT}?year=${year}` : ENDPOINT, { signal }),
  });
  const save = useMutation({
    mutationFn: (change: Change) => "grants" in change
      ? load(ENDPOINT, { method: "POST", body: JSON.stringify({ year: change.year, quotas: change.grants.map((g) => ({ employee_id: g.person.id, days: g.days })) }) })
      : load(ENDPOINT, { method: "PUT", body: JSON.stringify(change) }),
    onSuccess: (_, change) => {
      if ("grants" in change) { setChosen(new Set()); setDays(""); setReview(false); }
      else setKind({ name: "", days: "" });
      return queryClient.invalidateQueries({ queryKey });
    },
  });

  const snapshot = ready && query.isSuccess ? query.data : undefined;
  const list = query.isFetching ? undefined : snapshot;
  const [previous, setPrevious] = useState(snapshot);
  if (previous !== snapshot) {
    setPrevious(snapshot);
    setChosen(new Set());
    setDays("");
    setReview(false);
  }
  const shownYear = list?.year ?? 0;
  const yearName = (y: number) => tx(`ปี ${y + 543}`, String(y));
  const count = (n: number) => tx(`${n} คน`, `${n} ${n === 1 ? "person" : "people"}`);
  const dayCount = (n: number) => tx(`${n} วัน`, `${n} ${n === 1 ? "day" : "days"}`);
  const people = list?.people ?? [];
  const missing = people.filter((p) => p.quota_days === null);
  const needle = find.trim().toLowerCase();
  const shown = needle ? people.filter((p) => p.name.toLowerCase().includes(needle)) : people;
  const open = (p: Person) => p.approver && !p.own;
  const shownMissing = shown.filter((p) => p.quota_days === null && open(p));
  const selected = people.filter((p) => chosen.has(p.id) && open(p));
  const same = wholeDays(days);
  const typed: Grant[] = same === null ? [] : selected.map((person) => ({ person, days: same }));
  const copied: Grant[] = selected.flatMap((person) => (person.previous_days === null || person.previous_days === person.quota_days ? [] : [{ person, days: person.previous_days }]));
  const tooLow = (review ? copied : typed).filter((g) => g.days + g.person.extra_days < g.person.used_days);
  const reset = () => { save.reset(); setReview(false); };
  const choose = (some: Person[], on: boolean) => {
    reset();
    setChosen((prior) => {
      const next = new Set(prior);
      for (const p of some) if (on) next.add(p.id); else next.delete(p.id);
      return next;
    });
  };
  const send = (grants: Grant[]) => { if (grants.length && !tooLow.length && !save.isPending) save.mutate({ year: shownYear, grants }); };
  const kindDays = wholeDays(kind.days);
  const sendKind = (e: FormEvent) => {
    e.preventDefault();
    if (kind.name.trim() && kindDays !== null && !save.isPending) save.mutate({ name: kind.name.trim(), days: kindDays });
  };
  const failed = (save.error as { code?: unknown } | null)?.code;
  const lowNames = tooLow.map((g) => `${g.person.name} (${dayCount(g.person.used_days)})`).join(", ");
  const low = tooLow.length > 0 && <p role="alert" className="cl-auth-alert m-0">{tx(
    `น้อยกว่าที่ใช้ไปแล้วหรือรออนุมัติ: ${lowNames}`, `Fewer than already used or waiting: ${lowNames}`)}</p>;

  return (
    <details id="leave-quotas" className="cl-card mt-3" open={linked}>
      <summary className="cursor-pointer py-3 font-semibold">
        {tx("วันลาพักร้อนของแต่ละคน", "Annual leave days")}
        {query.isError && <span role="alert"> · {tx("โหลดวันลาไม่ได้", "Could not load leave days.")}</span>}
        {list && people.length > 0 && <>{" "}<span className="cl-badge tabular-nums">{missing.length
          ? tx(`${yearName(shownYear)} ยังไม่มีวันลา ${count(missing.length)}`, `${shownYear}: ${missing.length} without days`)
          : tx(`${yearName(shownYear)} ตั้งครบทุกคน`, `${shownYear}: everyone has days`)}</span></>}
      </summary>
      <div className="grid gap-3">
        <p className="cl-page-sub m-0!">{tx(
          "ใส่จำนวนตามระเบียบของบริษัทและกฎหมาย ระบบไม่กำหนดตัวเลขให้ ปีใหม่เริ่มจากไม่มีวันลาจนกว่าคุณจะยืนยัน และวันที่เหลือไม่ยกไปเอง",
          "Follow your company's policy and the law; the app sets no number. A new year has no days until you confirm them, and unused days do not carry over by themselves.")}</p>
        {!ready || query.isPending || query.isFetching ? <p role="status">{tx("กำลังโหลด…", "Loading…")}</p>
          : !list ? (
            <button type="button" className="cl-btn" onClick={() => void query.refetch()}>{tx("ลองใหม่", "Try again")}</button>
          ) : <>
            {!people.length ? <p role="status">{tx("ยังไม่มีพนักงานที่มีบัญชีผู้ใช้ในสาขาที่คุณดูแล", "No staff with an account in the branches you look after.")}</p> : <>
              <div className="grid gap-1">
                <label htmlFor={`${ids}-year`} className="cl-auth-label">{tx("ปี", "Year")}</label>
                <select id={`${ids}-year`} className="cl-select min-h-[44px]! w-full" value={shownYear} onChange={(e) => { reset(); setChosen(new Set()); setYear(Number(e.target.value)); }}>
                  {list.years.map((y) => <option key={y.year} value={y.year}>{yearName(y.year)}{y.missing > 0 && tx(` · ยังไม่มี ${count(y.missing)}`, ` · ${y.missing} without days`)}</option>)}
                </select>
              </div>
              <div className="grid gap-1">
                <label htmlFor={`${ids}-find`} className="cl-auth-label">{tx("ค้นหาชื่อ", "Search names")}</label>
                <input id={`${ids}-find`} type="search" className="cl-input min-h-11 w-full min-w-0! text-base" autoComplete="off" value={find} onChange={(e) => setFind(e.target.value)} />
              </div>
              {shownMissing.length > 0 && (
                <button type="button" className="cl-btn min-h-11 justify-self-start" onClick={() => choose(shownMissing, true)}>
                  {tx(`เลือกคนที่ยังไม่มีวันลา (${shownMissing.length})`, `Select those without days (${shownMissing.length})`)}
                </button>
              )}
              <ul className="m-0 max-h-[50dvh] list-none overflow-y-auto p-0" aria-label={tx("พนักงาน", "Staff")}>
                {shown.map((p) => (
                  <li key={p.id} className="border-t border-[var(--border)]">
                    <label className="flex min-h-[44px] items-center gap-3 py-2">
                      <input type="checkbox" className="size-5 shrink-0" checked={chosen.has(p.id) && open(p)} disabled={!open(p)} onChange={(e) => choose([p], e.target.checked)} />
                      <span className="min-w-0 [overflow-wrap:anywhere]">
                        <strong>{p.name}</strong>{p.branch && <span className="text-[var(--muted-ink)]"> · {p.branch}</span>}<br />
                        {p.quota_days === null ? <span className="font-semibold text-[var(--warn)]">{tx("ยังไม่มีวันลา", "No days set")}</span>
                          : <>{dayCount(p.quota_days)}{p.extra_days > 0 && tx(` + สะสม ${p.extra_days}`, ` + ${p.extra_days} earned`)}{tx(` · ใช้ไป ${p.used_days}`, ` · ${p.used_days} used`)}</>}
                        {p.previous_days !== null && <span className="text-[var(--muted-ink)]"> · {yearName(shownYear - 1)} {dayCount(p.previous_days)}</span>}
                        {p.own ? <><br />{tx("ให้ฝ่ายบุคคลหรือผู้ดูแลระบบคนอื่นตั้งของคุณ", "Someone else in HR or an admin sets yours.")}</>
                          : !p.approver && <><br />{tx("ตั้งผู้อนุมัติของคนนี้ก่อน", "Set this person's approver first.")}</>}
                      </span>
                    </label>
                  </li>
                ))}
                {!shown.length && <li role="status">{tx("ไม่พบชื่อนี้", "No matching name.")}</li>}
              </ul>
              {review ? (
                <section className="grid gap-2" aria-label={tx("ตรวจก่อนยืนยัน", "Check before you confirm")}>
                  <strong>{tx(`วันลา${yearName(shownYear)} ตามตัวเลข${yearName(shownYear - 1)}`, `${shownYear} days, from the ${shownYear - 1} numbers`)}</strong>
                  <ul className="m-0 max-h-[40dvh] overflow-y-auto pl-5">
                    {copied.map((g) => <li key={g.person.id} className="[overflow-wrap:anywhere]">{g.person.name} · {dayCount(g.days)}</li>)}
                  </ul>
                  {low}
                  <button type="button" className="cl-btn cl-btn-primary min-h-[52px]! w-full! justify-center!" disabled={!copied.length || tooLow.length > 0 || save.isPending} onClick={() => send(copied)}>
                    {save.isPending ? tx("กำลังบันทึก…", "Saving…") : tx(`ยืนยันให้ ${count(copied.length)}`, `Confirm for ${count(copied.length)}`)}
                  </button>
                  <button type="button" className="cl-btn min-h-11 justify-center!" onClick={reset}>{tx("ยังไม่ยืนยัน", "Not yet")}</button>
                </section>
              ) : (
                <form className="grid gap-2" onSubmit={(e) => { e.preventDefault(); send(typed); }}>
                  {copied.length > 0 && (
                    <button type="button" className="cl-btn min-h-11 justify-center!" onClick={() => { save.reset(); setReview(true); }}>
                      {tx(`ใช้ตัวเลข${yearName(shownYear - 1)} ของแต่ละคน (${count(copied.length)})`, `Use each person's ${shownYear - 1} number (${count(copied.length)})`)}
                    </button>
                  )}
                  <label htmlFor={`${ids}-days`} className="cl-auth-label">{tx("จำนวนวันลาพักร้อนต่อปี (วันเต็ม)", "Annual leave days a year (whole days)")}</label>
                  <input id={`${ids}-days`} className="cl-input min-h-11 w-full min-w-0! text-base" inputMode="numeric" autoComplete="off" value={days}
                    aria-invalid={days !== "" && same === null ? true : undefined} aria-describedby={days !== "" && same === null ? `${ids}-days-error` : undefined}
                    onChange={(e) => { save.reset(); setDays(e.target.value); }} />
                  {days !== "" && same === null && <p id={`${ids}-days-error`} role="alert" className="m-0">{tx("ใส่จำนวนเต็ม 0 ถึง 366", "Enter a whole number from 0 to 366.")}</p>}
                  {low}
                  <button type="submit" className="cl-btn cl-btn-primary min-h-[52px]! w-full! justify-center!" disabled={!typed.length || tooLow.length > 0 || save.isPending}>
                    {save.isPending ? tx("กำลังบันทึก…", "Saving…")
                      : selected.length ? tx(`บันทึก${yearName(shownYear)} ให้ ${count(selected.length)}`, `Save ${shownYear} for ${count(selected.length)}`)
                      : tx("เลือกพนักงานก่อน", "Select staff first")}
                  </button>
                </form>
              )}
            </>}
            {save.isSuccess && <p role="status" className="m-0">{"grants" in save.variables
              ? tx(`บันทึกวันลา${yearName(save.variables.year)} ให้ ${count(save.variables.grants.length)} แล้ว`, `Saved ${save.variables.year} days for ${count(save.variables.grants.length)}.`)
              : tx("บันทึกประเภทการลาแล้ว", "Kind of leave saved.")}</p>}
            {save.isError && <p role="alert" className="cl-auth-alert m-0">{
              failed === "quota_below_used" ? tx("น้อยกว่าที่มีคนใช้ไปแล้วหรือรออนุมัติ ยังไม่มีการบันทึก", "Fewer than someone has used or asked for. Nothing was saved.")
              : failed === "approver_missing" ? tx("บางคนที่เลือกยังไม่มีผู้อนุมัติ ตั้งผู้อนุมัติก่อน ยังไม่มีการบันทึก", "Someone you selected has no approver. Set one first. Nothing was saved.")
              : failed === "own_quota" ? tx("ตั้งวันลาของตัวเองไม่ได้ ยังไม่มีการบันทึก", "You cannot set your own days. Nothing was saved.")
              : failed === "forbidden" ? tx("คุณตั้งวันลาให้บางคนที่เลือกไม่ได้ ยังไม่มีการบันทึก", "You cannot set days for someone you selected. Nothing was saved.")
              : failed === "bad_request" ? tx("ตรวจชื่อและจำนวนวันอีกครั้ง ยังไม่มีการบันทึก", "Check the name and the number of days. Nothing was saved.")
              : tx("ยังไม่ได้รับการยืนยันการบันทึก ลองอีกครั้ง", "The change was not confirmed. Try again.")}</p>}

            <section className="grid gap-2 border-t border-[var(--border)] pt-3">
              <h3 className="m-0 text-base font-semibold">{tx("การลาประเภทอื่น (ทุกคนได้เท่ากัน)", "Other kinds of leave (the same for everyone)")}</h3>
              {!list.types.length && <p className="m-0">{tx("ยังไม่มี ตอนนี้ทุกการลารวมถึงลาป่วยหักจากวันลาพักร้อน", "None yet. Every absence, sick leave too, now uses annual leave days.")}</p>}
              <ul className="m-0 list-none p-0">
                {list.types.map((t) => (
                  <li key={t.name} className="cl-row min-h-11 justify-between border-t border-[var(--border)] py-1">
                    <span className="min-w-0 [overflow-wrap:anywhere]">{valueLabel(t.name, locale)} · {t.quota_days === null ? tx("หักจากวันลาพักร้อน", "uses annual leave days") : tx(`${t.quota_days} วันต่อปี`, `${t.quota_days} days a year`)}</span>
                    {list.can_set_types && <button type="button" className="cl-btn min-h-11" disabled={save.isPending} aria-label={tx(`เลิกใช้ ${t.name}`, `Stop using ${valueLabel(t.name, locale)}`)}
                      onClick={() => save.mutate({ name: t.name })}>{tx("เลิกใช้", "Stop using")}</button>}
                  </li>
                ))}
              </ul>
              {list.can_set_types ? (
                <form className="grid gap-2" onSubmit={sendKind}>
                  <label htmlFor={`${ids}-kind`} className="cl-auth-label">{tx("ชื่อประเภท เช่น ลาป่วย", "Name, such as ลาป่วย (sick leave)")}</label>
                  <input id={`${ids}-kind`} className="cl-input min-h-11 w-full min-w-0! text-base" list={`${ids}-kinds`} maxLength={120} autoComplete="off" value={kind.name} onChange={(e) => { save.reset(); setKind({ ...kind, name: e.target.value }); }} />
                  <datalist id={`${ids}-kinds`}>{["ลาป่วย", "ลากิจ", "ลาคลอดบุตร", "ลาอุปสมบท"].map((name) => <option key={name} value={name}>{valueLabel(name, locale)}</option>)}</datalist>
                  <label htmlFor={`${ids}-kind-days`} className="cl-auth-label">{tx("จำนวนวันต่อปี", "Days a year")}</label>
                  <input id={`${ids}-kind-days`} className="cl-input min-h-11 w-full min-w-0! text-base" inputMode="numeric" autoComplete="off" value={kind.days} onChange={(e) => { save.reset(); setKind({ ...kind, days: e.target.value }); }} />
                  <button type="submit" className="cl-btn min-h-11 justify-center!" disabled={!kind.name.trim() || kindDays === null || save.isPending}>{tx("บันทึกประเภทการลา", "Save this kind of leave")}</button>
                </form>
              ) : <p className="cl-page-sub m-0!">{tx("เจ้าของหรือผู้ดูแลระบบเป็นผู้ตั้ง", "An owner or admin sets these.")}</p>}
            </section>
          </>}
      </div>
    </details>
  );
}
