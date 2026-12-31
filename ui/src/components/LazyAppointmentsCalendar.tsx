import { useId } from "react";
import { DayPicker } from "react-day-picker";
import { th } from "react-day-picker/locale/th";
import "react-day-picker/style.css";
import "./appointments-calendar.css";

// "ธันวาคม 2569": the Thai locale alone would print the Christian year.
const THAI_MONTH = new Intl.DateTimeFormat("th-TH", { month: "long", year: "numeric" });

export default function LazyAppointmentsCalendar({
  selected,
  onSelect,
  thai = false,
}: {
  selected: Date | undefined;
  onSelect: (day: Date | undefined) => void;
  thai?: boolean;
}) {
  const helpId = useId();
  const label = thai ? "กรองนัดหมายตามวันที่" : "Filter appointments by date";
  return (
    <div className="cl-card inline-block max-w-full overflow-x-auto" role="group" aria-label={label} aria-describedby={helpId}>
      <div className="mb-2 w-0 min-w-full [overflow-wrap:anywhere]">
        <strong>{label}</strong>
        <p id={helpId} className="cl-page-sub">
          {thai
            ? "เลือกวันเพื่อกรองนัดหมายที่โหลดแล้วตามเวลากรุงเทพฯ เลือกวันเดิมอีกครั้งเพื่อดูทั้งหมด"
            : "Select a date to filter loaded appointments by Bangkok time. Select it again to show all."}
        </p>
      </div>
      <div className="cl-row mb-2">
        <span role="status">{selected
          ? selected.toLocaleDateString(thai ? "th-TH" : "en-GB", { dateStyle: "long" })
          : (thai ? "ทุกวันที่โหลดแล้ว" : "All loaded dates")}</span>
        <button type="button" className="cl-btn min-h-11" disabled={!selected} onClick={() => onSelect(undefined)}>
          {thai ? "ล้างตัวกรองวันที่" : "Clear date filter"}
        </button>
      </div>
      <DayPicker
        mode="single"
        selected={selected}
        onSelect={onSelect}
        locale={thai ? th : undefined}
        formatters={thai ? { formatCaption: (month) => THAI_MONTH.format(month) } : undefined}
      />
    </div>
  );
}
