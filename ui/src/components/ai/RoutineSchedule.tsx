import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { fetchJSON, HttpError } from "../../lib/api";
import { bangkokInput, finished, scheduleTime, type Routine } from "../../lib/personalInbox";

type Draft = Pick<Routine, "kind" | "title" | "cadence" | "next_run_at">;
type Command = { path: "routines/state"; body: {id:string; enabled:boolean} }
  | { path: "routines/cancel"; body: {id:string} }
  | { path: "routines"; body: Draft & {id:string; bot_id:string; revision?:string} };

export default function RoutineSchedule({th, bots, initial, items, harness, date, refresh}: {
  th: boolean;
  bots: {id:string; name:string}[];
  initial: {bot?:string; id?:string};
  items: Routine[];
  harness: boolean;
  date(iso:string): string;
  refresh(): Promise<unknown>;
}) {
  const tx = (thai:string, english:string) => th ? thai : english;
  const [bot, setBot] = useState(initial.bot || bots[0]?.id);
  const [draft, setDraft] = useState<Draft>();
  const [id, setId] = useState("");
  const [revision, setRevision] = useState<string>();
  const [confirm, setConfirm] = useState<string>();
  const [invalid, setInvalid] = useState(false);
  const cadence = {once:tx("ครั้งเดียว","Once"),daily:tx("ทุกวัน","Daily"),weekdays:tx("จันทร์–ศุกร์","Weekdays"),weekly:tx("ทุกสัปดาห์","Weekly")};
  const kind = {briefing:tx("สรุปภาพรวม","Briefing"),approvals:tx("คำขอรออนุมัติ","Pending approvals"),due:tx("เตือนใน 24 ชม. และยังไม่อ่าน","Next 24h and unread")};
  function start(r?: Routine) {
    setId(r?.id ?? crypto.randomUUID());
    setRevision(r?.revision);
    setDraft({
      title:r?.title ?? "", cadence:r?.cadence ?? "daily", kind:r?.kind ?? "briefing",
      next_run_at:bangkokInput(r ? Date.parse(r.next_run_at) : Date.now() + 3600000),
    });
    setInvalid(false);
  }
  const write = useMutation({
    networkMode:"always",
    mutationFn: ({path,body}:Command) => fetchJSON("/api/v2/ai/" + path, {method:"POST",body:JSON.stringify(body)}),
    onSuccess: async () => {
      setConfirm(undefined);
      setDraft(undefined);
      await refresh();
    },
  });
  function update(fields: Partial<Draft>) {
    if (write.isError) {
      if (!revision) setId(crypto.randomUUID());
      write.reset();
    }
    setDraft({...draft!, ...fields});
    setInvalid(false);
  }
  const selected = bots.some(b => b.id === bot);
  const list = items.filter(i => i.bot_id === bot).sort((a,b) => Number(b.id === initial.id) - Number(a.id === initial.id));
  const back = tx("กลับ","Back");
  const cancel = tx("ยกเลิกตาราง","Cancel routine");
  const add = tx("เพิ่มงานประจำ","New routine");
  const problem = write.error instanceof HttpError ? write.error.status : 0;
  if (!bots.length) return <p>{tx("ไม่มีผู้ช่วยที่ได้รับมอบหมาย","No assigned assistant.")}</p>;
  return <>
    <label>{tx("ผู้ช่วย","Assistant")}
      <select value={selected ? bot : ""} disabled={write.isPending || (!!draft && selected)} onChange={e => {
        setBot(e.target.value); setConfirm(undefined); setDraft(undefined); write.reset();
      }}>
        {!selected && <option disabled value="">{tx("เลือกผู้ช่วย","Choose an assistant")}</option>}
        {bots.map(b => <option key={b.id} value={b.id}>{b.name}</option>)}
      </select>
    </label>
    <small>{tx("ส่งเฉพาะสรุปในกล่องข้อความตามการตั้งค่าแจ้งเตือน ไม่มีการสั่งงานแทนคุณ","Read-only inbox summaries follow your notification settings. No actions are run.")}</small>
    {write.isError && <p role="alert">{problem === 403 ? tx("ไม่มีสิทธิ์ ลองโหลดใหม่","Access denied. Refresh the list.")
      : problem === 409 ? tx("ตารางเปลี่ยนแล้ว กดย้อนกลับแล้วโหลดใหม่","Schedule changed. Go back and refresh.")
      : problem === 400 ? tx("ตรวจชื่อและวันเวลาอีกครั้ง","Check the name and time.")
      : tx("ยังยืนยันผลไม่ได้ โหลดใหม่เพื่อตรวจสอบหรือลองอีกครั้ง","Result unknown. Refresh to check or retry.")}</p>}
    {write.isPending && <p role="status">{tx("กำลังบันทึก…","Saving…")}</p>}
    {selected && <fieldset disabled={write.isPending}>
      {draft ? <form onSubmit={e => {
        e.preventDefault();
        const next_run_at = scheduleTime(draft.next_run_at,draft.cadence,Date.now());
        const title = draft.title.trim();
        if (!next_run_at || !title || [...title].length > 100) return setInvalid(true);
        write.mutate({path:"routines",body:{...draft,id,revision,bot_id:bot,title,next_run_at}});
      }}>
        <label>{tx("ชื่องาน","Name")}<input required value={draft.title} onChange={e => update({title:e.target.value})}/></label>
        <label>{tx("สรุป","Summary")}<select value={draft.kind} onChange={e => update({kind:e.target.value as Routine["kind"]})}>
          {Object.entries(kind).filter(([k]) => !harness || k !== "approvals").map(([k,v]) => <option key={k} value={k}>{v}</option>)}
        </select></label>
        <label>{tx("ความถี่","Repeat")}<select value={draft.cadence} onChange={e => update({cadence:e.target.value as Routine["cadence"]})}>
          {Object.entries(cadence).map(([k,v]) => <option key={k} value={k}>{v}</option>)}
        </select></label>
        <label>{tx("ครั้งแรก · เวลากรุงเทพฯ","First run · Bangkok time")}<input required type="datetime-local" value={draft.next_run_at}
          onChange={e => update({next_run_at:e.target.value})}/></label>
        {invalid && <p role="alert">{tx("ชื่อ 1–100 ตัวอักษร เลือกเวลาในอนาคตภายใน 366 วันตามวันทำซ้ำ","Use 1–100 characters and a future time within 366 days that matches the repeat days.")}</p>}
        <div className="pi-actions">
          <button className="cl-btn" type="submit">{tx("บันทึก","Save")}</button>
          <button className="cl-btn" type="button" onClick={() => {setDraft(undefined); write.reset();}}>{back}</button>
        </div>
      </form> : <>
        <button className="cl-btn" disabled={!!confirm} onClick={() => {write.reset(); start();}}>+ {add}</button>
        {!list.length && <p>{tx("ยังไม่มีงานประจำ","No routines yet.")}</p>}
        {list.map(r => <article key={r.id} data-unread={r.id === initial.id}>
          <strong>{r.title}</strong>
          <small>{kind[r.kind]} · {cadence[r.cadence]} · {finished(r) ? tx("เสร็จแล้ว","Completed") : r.enabled ? tx("ครั้งถัดไป","Next") : tx("พักอยู่","Paused")} {date(finished(r) ? r.last_run_at! : r.next_run_at)}</small>
          {confirm === r.id ? <>
            <p>{tx("ยกเลิกตารางนี้ถาวรหรือไม่","Permanently cancel this routine?")}</p>
            <div className="pi-actions">
              <button className="cl-btn" onClick={() => write.mutate({path:"routines/cancel",body:{id:r.id}})}>{tx("ยืนยัน","Confirm")}</button>
              <button className="cl-btn" onClick={() => {setConfirm(undefined);write.reset();}}>{back}</button>
            </div>
          </> : !confirm && <div className="pi-actions">
            {!finished(r) && <>
              <button className="cl-btn" onClick={() => write.mutate({path:"routines/state",body:{id:r.id, enabled:!r.enabled}})}>{r.enabled ? tx("พัก","Pause") : tx("ทำต่อ","Resume")}</button>
              <button className="cl-btn" disabled={!r.revision || (harness && r.kind === "approvals")} onClick={() => {write.reset(); start(r);}}>{tx("เปลี่ยนตาราง","Reschedule")}</button>
            </>}
            <button className="cl-btn" onClick={() => setConfirm(r.id)}>{cancel}</button>
          </div>}
        </article>)}
      </>}
    </fieldset>}
  </>;
}
