import { AlertTriangle, Lock, ZoomIn, ZoomOut } from "lucide-react";
import { useEffect, useRef, useState, type PointerEvent } from "react";
import { useI18n } from "../../lib/i18n";
import type { NamedKey, WorkflowStep } from "../../lib/workflow";
import { canFollow, conditionText, layout, nameOf } from "./SetupModel";

const W = 150, H = 130, GAP_X = 40, GAP_Y = 28, END = 88, PAD = 12;

/**
 * The steps as connected boxes, for a mouse or a finger on a wide screen. The step list next to it holds the same steps and
 * every action, so this picture is kept out of the way of the keyboard and of screen readers.
 */
export function SetupCanvas({ steps, facts, selected, editable, bad, roleName, onSelect, onInsert, onConnect }: {
  steps: WorkflowStep[];
  facts: NamedKey[];
  selected: string | null;
  editable: boolean;
  bad: (key: string) => boolean;
  roleName: (key: string | null) => string;
  onSelect: (key: string) => void;
  onInsert: (from: string | null, to: string | null) => void;
  onConnect: (from: string, to: string) => void;
}) {
  const th = useI18n().locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const board = useRef<HTMLDivElement>(null);
  const world = useRef<HTMLDivElement>(null);
  const [room, setRoom] = useState(0);
  const [text, setText] = useState(1); // how much larger than usual this person reads
  const [full, setFull] = useState(false);
  const [linking, setLinking] = useState<string | null>(null);
  const [pointer, setPointer] = useState<{ x: number; y: number } | null>(null);
  const [refused, setRefused] = useState(false);
  const source = editable && steps.some((s) => s.key === linking) ? linking : null;

  useEffect(() => {
    const el = board.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => {
      setRoom(el.clientWidth);
      setText(Math.max(1, parseFloat(getComputedStyle(document.documentElement).fontSize) / 16 || 1));
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  useEffect(() => {
    if (!source) return;
    const stop = (e: KeyboardEvent) => { if (e.key === "Escape") { setLinking(null); setPointer(null); } };
    window.addEventListener("keydown", stop);
    return () => window.removeEventListener("keydown", stop);
  }, [source]);

  const { at, cols, rows } = layout(steps);
  const loops = steps.flatMap((s) => s.outcomes.filter((o) => o.goto && at.has(o.goto)).map((o) => ({ from: s.key, to: o.goto!, name: nameOf(o, th) })));
  const top = PAD + (loops.length ? 34 + loops.length * 22 : 0);
  const left = (col: number) => PAD + END + GAP_X + col * (W + GAP_X);
  const height = top + rows * (H + GAP_Y) - GAP_Y + PAD;
  const width = left(cols) + END + PAD;
  const box = (key: string) => { const p = at.get(key)!; return { x: left(p.col), y: top + p.row * (H + GAP_Y) }; };
  const mean = (keys: string[]) => keys.reduce((sum, k) => sum + box(k).y, 0) / (keys.length || 1) + H / 2;
  const roots = steps.filter((s) => !s.after.some((a) => at.has(a))).map((s) => s.key);
  const ends = steps.filter((s) => !steps.some((n) => n.after.includes(s.key))).map((s) => s.key);
  const startY = steps.length ? mean(roots) : top + H / 2, endY = steps.length ? mean(ends) : startY;
  const scale = text * (full || !room ? 1 : Math.min(1, Math.max(0.66, room / width)));

  const edges = [
    ...roots.map((to) => ({ from: null as string | null, to: to as string | null })),
    ...steps.flatMap((s) => s.after.filter((a) => at.has(a) && at.get(a)!.col < at.get(s.key)!.col).map((from) => ({ from, to: s.key }))),
    ...ends.map((from) => ({ from, to: null })),
  ].map(({ from, to }) => {
    const x1 = from ? box(from).x + W : PAD + END, y1 = from ? box(from).y + H / 2 : startY;
    const x2 = to ? box(to).x : left(cols), y2 = to ? box(to).y + H / 2 : endY;
    const bend = x2 - GAP_X, mid = bend + GAP_X / 2; // straight along its own row, then one curve in the last gap
    return { from, to, d: `M${x1} ${y1}H${bend}C${mid} ${y1} ${mid} ${y2} ${x2 - 5} ${y2}`,
      // A point on that curve, t from 0 to 1.
      on: (t: number) => ({ x: bend + GAP_X * (1.5 * t * (1 - t) + t ** 3), y: y1 + (y2 - y1) * (3 * t * t - 2 * t ** 3) }) };
  });
  // Curves cross in the middle of a gap: slide a button along its own link until none covers another.
  const pluses: { x: number; y: number }[] = [];
  for (const e of edges) {
    const spots = [0.5, 0.3, 0.7, 0.2, 0.8, 0.1, 0.9].map(e.on);
    pluses.push(spots.find((p) => pluses.every((q) => Math.hypot(p.x - q.x, p.y - q.y) > 28)) ?? spots[0]);
  }
  const locked = (key: string | null) => !!steps.find((s) => s.key === key)?.locked;

  // Bring an opened step into view when the picture is wider than its frame.
  useEffect(() => {
    const el = board.current;
    if (!el?.scrollTo || !selected || !at.has(selected)) return;
    el.scrollTo({ left: box(selected).x * scale - el.clientWidth / 2 + (W / 2) * scale });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selected, room]);

  const connect = (from: string, to: string) => {
    setLinking(null); setPointer(null);
    const ok = canFollow(steps, from, to);
    setRefused(!ok);
    if (ok) onConnect(from, to);
  };
  const place = (e: PointerEvent) => {
    const rect = world.current!.getBoundingClientRect();
    return { x: (e.clientX - rect.left) / scale, y: (e.clientY - rect.top) / scale };
  };
  const drop = (e: PointerEvent, from: string) => {
    const to = document.elementFromPoint(e.clientX, e.clientY)?.closest<HTMLElement>("[data-step]")?.dataset.step;
    setPointer(null);
    if (to && to !== from) connect(from, to); // let go on its own box: wait for a click on the next one
  };

  return (
    <div className="wfs-canvas" aria-hidden="true" onMouseDown={(e) => e.preventDefault()}>
      {(source || refused) && (
        <p className="wfs-linking">{source
          ? tx("เลือกกล่องปลายทาง หรือกด Esc เพื่อยกเลิก", "Choose the box that comes next, or press Esc to cancel.")
          : tx("เชื่อมไม่ได้ เพราะขั้นตอนจะรอกันเป็นวง", "These cannot be connected: the steps would wait for each other in a circle.")}</p>
      )}
      <div ref={board} className="wfs-board">
        <div style={{ width: width * scale, height: height * scale }}>
          <div ref={world} className="wfs-world" style={{ width, height, transform: `scale(${scale})` }}>
            <svg width={width} height={height}>
              <defs><marker id="wfs-arrow" viewBox="0 0 8 8" refX="6" refY="4" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0 0L8 4L0 8z" /></marker></defs>
              {edges.map((e) => (
                <path key={`${e.from}>${e.to}`} d={e.d} markerEnd="url(#wfs-arrow)" data-active={(!!selected && (e.from === selected || e.to === selected)) || undefined} />
              ))}
              {loops.map((l, i) => {
                const a = box(l.from), b = box(l.to), peak = top - 26 - i * 22;
                return <path key={l.from + l.to + i} className="wfs-loop" markerEnd="url(#wfs-arrow)" d={`M${a.x + W / 2} ${a.y}C${a.x + W / 2} ${peak} ${b.x + W / 2} ${peak} ${b.x + W / 2} ${b.y - 5}`} />;
              })}
              {source && pointer && <path className="wfs-loop" d={`M${box(source).x + W} ${box(source).y + H / 2}L${pointer.x} ${pointer.y}`} />}
            </svg>
            {loops.map((l, i) => {
              const a = box(l.from), b = box(l.to);
              return <span key={l.from + l.to + i} className="wfs-loop-name" style={{ left: (a.x + b.x + W) / 2, top: top - 30 - i * 22 }}>{l.name}</span>;
            })}
            <div className="wfs-end" style={{ left: PAD, top: startY, width: END }}>{tx("เปิดเคส", "Case opens")}</div>
            <div className="wfs-end" style={{ left: left(cols), top: endY, width: END }}>{tx("จบเคส", "Case ends")}</div>
            {steps.map((s) => {
              const condition = conditionText(s, facts, th);
              return (
                <div key={s.key} className="wfs-box" data-step={s.key} data-selected={selected === s.key || undefined} data-bad={bad(s.key) || undefined}
                  data-when={!!s.when || undefined} data-linking={source === s.key || undefined} style={{ left: box(s.key).x, top: box(s.key).y, width: W, height: H }}>
                  <button type="button" tabIndex={-1} title={nameOf(s, th)} data-testid={`box-${s.key}`}
                    onClick={() => { setRefused(false); if (source && source !== s.key) connect(source, s.key); else { setLinking(null); onSelect(s.key); } }}>
                    <b>{nameOf(s, th)}</b>
                    <span>{s.assignee === "expense_manager" ? tx("หัวหน้าของผู้เบิก", "The claimant's manager") : roleName(s.role) || tx("ยังไม่เลือกคน", "No one yet")}</span>
                    <span>
                      {s.locked && <Lock size={14} />}{bad(s.key) && <AlertTriangle size={14} className="text-[var(--danger)]" />}
                      {s.block === "notify" ? tx("แจ้งให้ทราบ", "Tells only") : `${s.minutes ?? "?"} ${tx("นาที", "min")}`}{s.skill && " + AI"}
                    </span>
                    {s.recheck_of ? <span>{tx("คนที่สองตรวจ", "Second person")}</span> : condition && <span className="wfs-when">{condition}</span>}
                  </button>
                  {editable && (
                    <button type="button" tabIndex={-1} className="wfs-dot" title={tx("ลากไปที่กล่องถัดไป", "Drag to the next box")} data-testid={`connect-${s.key}`}
                      onPointerDown={(e) => { if (e.button) return; setRefused(false); setLinking(s.key); e.currentTarget.setPointerCapture?.(e.pointerId); }}
                      onPointerMove={(e) => { if (source === s.key && e.currentTarget.hasPointerCapture(e.pointerId)) setPointer(place(e)); }}
                      onPointerUp={(e) => drop(e, s.key)} onPointerCancel={() => { setLinking(null); setPointer(null); }} />
                  )}
                </div>
              );
            })}
            {editable && !source && edges.map((e, i) => !(locked(e.from) && locked(e.to)) && (
              <button key={`${e.from}>${e.to}`} type="button" tabIndex={-1} className="wfs-plus" style={{ left: pluses[i].x, top: pluses[i].y }} title={tx("เพิ่มขั้นตอนตรงนี้", "Add a step here")}
                data-testid={`insert-${e.from ?? "start"}-${e.to ?? "end"}`} onClick={() => onInsert(e.from, e.to)}>+</button>
            ))}
          </div>
        </div>
      </div>
      {room > 0 && room < width && (
        <button type="button" tabIndex={-1} className="cl-btn wfs-zoom" onClick={() => setFull(!full)}>
          {full ? <ZoomOut size={16} /> : <ZoomIn size={16} />}{full ? tx("ย่อให้พอดี", "Fit") : tx("ขยาย", "Zoom in")}
        </button>
      )}
    </div>
  );
}
