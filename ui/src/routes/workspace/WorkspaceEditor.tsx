import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useId, useLayoutEffect, useRef, useState } from "react";
import { useAccess, useAuthSession } from "../../components/AuthGate";
import { useToast } from "../../components/ToastProvider";
import { fetchJSON, HttpError, writeErrorKey } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { AttachmentRejected, attachmentErrorText, DOCUMENT_ACCEPT, uploadDriveFile } from "../../lib/storageFilesApi";

type Kind = "drive" | "meetings";
type Item = Record<string, unknown>;
interface Edit { action: "create" | "edit" | "delete"; row: Item }

export function useWorkspaceEditor(kind: Kind) {
  const { locale } = useI18n();
  const th = locale === "th";
  const access = useAccess();
  const { session } = useAuthSession();
  const [edit, setEdit] = useState<Edit>();
  const drive = kind === "drive";
  const canEdit = access.can(kind, "edit");
  const canDelete = access.can(kind, "delete");
  const add = drive ? (th ? "อัปโหลดไฟล์" : "Upload file") : (th ? "สร้างการประชุม" : "Schedule meeting");
  function details(row: Item) {
    if (!("site_code" in row)) return null;
    const scope = <small className="block font-normal">{row.site_code ? (th ? "สาขา " : "Branch ") + String(row.site_code) : th ? "ใช้ร่วมกัน" : "Shared"}</small>;
    if ((!canEdit && !canDelete) || !row.id || (!drive && (row.room !== "scheduled" || !row.updated_at))) return scope;
    return <>{scope}
      <div className="flex flex-wrap gap-2 mt-2" onClick={e => e.stopPropagation()} onKeyDown={e => e.stopPropagation()}>
        {canEdit && <button className="cl-btn" type="button" onClick={() => setEdit({ action: "edit", row })}>
          {drive ? (th ? "เปลี่ยนชื่อ" : "Rename") : (th ? "แก้ไข" : "Edit")}
        </button>}
        {canDelete && <button className="cl-btn" type="button" onClick={() => setEdit({ action: "delete", row })}>
          {drive ? (th ? "ย้ายไปถังขยะ" : "Move to trash") : (th ? "ยกเลิกนัด" : "Cancel meeting")}
        </button>}
      </div></>;
  }
  const controls = <>
    {access.can(kind, "create") && <button className="cl-btn cl-btn-primary" type="button" data-testid={kind + "-create"}
      onClick={() => setEdit({ action: "create", row: {} })}>{add}</button>}
    {edit && <Editor key={kind + edit.action} kind={kind} edit={edit} close={() => setEdit(undefined)}
      branch={(edit.action === "create" ? session?.operating_site : edit.row.site_code) as string | undefined} />}
  </>;
  return { details, controls };
}

// The schedule is in Thailand time even on a device in a different time zone.
export function bangkokInput(value: unknown) {
  const time = typeof value === "string" ? Date.parse(value) : NaN;
  return Number.isFinite(time) ? new Date(time + 7 * 3600000).toISOString().slice(0, 16) : "";
}

function Editor({ kind, edit: { action, row }, branch, close }: {
  kind: Kind; edit: Edit; branch?: string; close: () => void;
}) {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const { pushToast } = useToast();
  const client = useQueryClient();
  const drive = kind === "drive";
  const create = action === "create";
  const removing = action === "delete";
  const url = "/api/v2/workspace/" + kind;
  const ref = useRef<HTMLDialogElement>(null);
  const heading = useId();
  const [name, setName] = useState(String((drive ? row.name : row.title) ?? ""));
  const [room, setRoom] = useState(String(row.room_name ?? ""));
  const [start, setStart] = useState(bangkokInput(row.starts_at));
  const [end, setEnd] = useState(bangkokInput(row.ends_at));
  const [file, setFile] = useState<File>();
  const wrongTime = !drive && !removing && !!start && !!end && end <= start;
  const title = drive ? (create ? (th ? "อัปโหลดไฟล์" : "Upload file") : removing ? (th ? "ย้ายไปถังขยะ" : "Move to trash") : (th ? "เปลี่ยนชื่อไฟล์" : "Rename file"))
    : create ? (th ? "สร้างการประชุม" : "Schedule meeting") : removing ? (th ? "ยกเลิกนัด" : "Cancel meeting") : (th ? "แก้ไขการประชุม" : "Edit meeting");
  useLayoutEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    return () => dialog?.close();
  }, []);
  const save = useMutation({
    retry: false,
    mutationFn: async () => {
      if (drive && create) {
        if (!file) throw new AttachmentRejected("empty_file");
        return uploadDriveFile(file);
      }
      await fetchJSON(url + (create ? "" : "/" + encodeURIComponent(String(row.id))), {
        method: create ? "POST" : removing ? "DELETE" : "PATCH",
        headers: !drive && !create ? { "X-Record-Updated-At": String(row.updated_at) } : {},
        body: removing ? undefined : JSON.stringify(drive
          ? { name: name.trim(), previous_name: row.name }
          : { title: name.trim(), room_name: room.trim(), starts_at: start + ":00+07:00", ends_at: end + ":00+07:00" }),
      });
    },
    onSuccess: async () => {
      await Promise.all([client.invalidateQueries({ queryKey: ["module", url] }), client.invalidateQueries({ queryKey: ["workspace", "summary"] })]);
      pushToast(t("savedSuccess"), "success");
      close();
    },
  });
  const blocked = save.isPending || wrongTime || (!removing && (drive && create ? !file : !name.trim() || (!drive && (!start || !end))));
  return <dialog ref={ref} className="cl-card cl-record p-4" aria-labelledby={heading} data-testid={kind + "-edit"}
    onCancel={event => { event.preventDefault(); if (!save.isPending) close(); }}>
    <form className="grid gap-3 min-w-0" onSubmit={event => { event.preventDefault(); if (!blocked) save.mutate(); }}>
      <h2 id={heading} className="cl-page-title">{title}</h2>
      <p className="cl-page-sub">{branch ? (th ? "สาขา " : "Branch ") + branch : (th ? "ใช้ร่วมกันตามสิทธิ์องค์กร" : "Shared according to workspace access")}</p>
      {removing ? <><strong className="wrap-anywhere">{name}</strong>
        <p>{drive ? (th ? "ไฟล์จะหายจากรายการ แต่ยังเก็บไว้ในถังขยะ" : "The file will be removed from the list and kept in the trash.")
          : (th ? "การประชุมนี้จะถูกยกเลิกสำหรับผู้ร่วมประชุมทุกคน" : "This cancels the meeting for all participants.")}</p></> :
        drive && create ? <label>{th ? "เลือกรูปหรือเอกสาร ไม่เกิน 25 MB" : "Choose an image or document up to 25 MB"}
          <input type="file" name="file" className="cl-input w-full min-w-0" required accept={DOCUMENT_ACCEPT} disabled={save.isPending} onChange={e => setFile(e.target.files?.[0])} />
        </label> : <>
          <label>{drive ? (th ? "ชื่อไฟล์พร้อมนามสกุลเดิม" : "File name including the original extension") : (th ? "หัวข้อ" : "Meeting title")}
            <input type="text" name="title" className="cl-input w-full" maxLength={drive ? 255 : 200} required value={name} onChange={e => setName(e.target.value)} disabled={save.isPending} />
          </label>
          {!drive && <>
            <label>{th ? "ห้องประชุม" : "Room"}<input className="cl-input w-full" name="room" value={room} maxLength={120} onChange={e => setRoom(e.target.value)} disabled={save.isPending}/></label>
            <label>{th ? "เริ่มตามเวลาไทย" : "Start (Bangkok)"}<input className="cl-input w-full min-w-0" type="datetime-local" required name="start" value={start} onChange={e => setStart(e.target.value)} disabled={save.isPending}/></label>
            <label>{th ? "สิ้นสุดตามเวลาไทย" : "End (Bangkok)"}<input className="cl-input w-full min-w-0" type="datetime-local" required name="end" value={end} onChange={e => setEnd(e.target.value)} disabled={save.isPending}/></label>
            {wrongTime && <p role="alert">{th ? "เวลาสิ้นสุดต้องอยู่หลังเวลาเริ่ม" : "End must be after start."}</p>}
          </>}
        </>}
      {save.isError && <p role="alert">{save.error instanceof AttachmentRejected ? attachmentErrorText(save.error, th)
        : save.error instanceof HttpError && save.error.status === 404 ? (th ? "รายการเปลี่ยนไปหรือเข้าถึงไม่ได้ โปรดโหลดรายการใหม่" : "Record changed or unavailable. Refresh the list.") : t(writeErrorKey(save.error))}</p>}
      <div className="flex flex-wrap justify-end gap-2">
        <button type="button" className="cl-btn" disabled={save.isPending} onClick={close}>{th ? "กลับ" : "Back"}</button>
        <button type="submit" className="cl-btn cl-btn-primary" disabled={blocked}>{save.isPending ? (th ? "กำลังบันทึก…" : "Saving…") : removing ? title : (th ? "บันทึก" : "Save")}</button>
      </div>
    </form>
  </dialog>;
}
