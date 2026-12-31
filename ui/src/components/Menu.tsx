import { MoreHorizontal } from "lucide-react";
import { useEffect, useId, useRef, useState, type KeyboardEvent, type MouseEvent, type ReactNode } from "react";
import { useI18n } from "../lib/i18n";
import { ShellPortal } from "./Portal";

/**
 * A button that opens a small menu of actions (the account menu and every page's single ⋯ menu).
 * Items are `<MenuItem>`s; choosing one closes the menu. Arrow keys move between items, Escape and
 * Shift-Tab close it and return focus to the trigger.
 */
export function MenuButton({
  label,
  trigger,
  testId,
  className = "",
  portal = false,
  header,
  children,
}: {
  /** Accessible name and tooltip of the trigger. */
  label: string;
  trigger: ReactNode;
  testId?: string;
  className?: string;
  portal?: boolean;
  header?: ReactNode;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const root = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const keyboard = useRef(false);
  const [mobile, setMobile] = useState(false);

  const openMenu = (fromKeyboard: boolean) => {
    keyboard.current = fromKeyboard;
    setMobile(Boolean(root.current?.closest?.(".is-openbot-mobile, .is-native")));
    setOpen(true);
  };

  const items = () => [...(menu.current?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not(:disabled)') ?? [])];
  const focusItem = (step: number) => {
    const list = items();
    if (list.length === 0) return;
    const at = list.indexOf(document.activeElement as HTMLButtonElement);
    list[(at + step + list.length) % list.length].focus();
  };

  useEffect(() => {
    if (!open) return;
    if (keyboard.current) items()[0]?.focus();
    const dismissOutside = (event: PointerEvent) => {
      if (event.target instanceof Node && !root.current?.contains(event.target) && !panel.current?.contains(event.target)) {
        setOpen(false);
      }
    };
    document.addEventListener("pointerdown", dismissOutside);
    return () => document.removeEventListener("pointerdown", dismissOutside);
  }, [open]);

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (open && (event.key === "Escape" || (event.key === "Tab" && event.shiftKey))) {
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
      button.current?.focus();
    } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      if (!open) openMenu(true);
      else focusItem(event.key === "ArrowDown" ? 1 : -1);
    }
  };

  const onMenuClick = (event: MouseEvent<HTMLDivElement>) => {
    if ((event.target as Element).closest('[role="menuitem"]:not([data-keep-open])')) {
      setOpen(false);
      if (event.detail === 0) {
        queueMicrotask(() => {
          if (document.activeElement === document.body && !document.querySelector('dialog[open], [aria-modal="true"]')) {
            button.current?.focus();
          }
        });
      }
    }
  };

  const actions = open && (
    <div ref={panel} className="cl-menu-panel">
      {header}
      <div ref={menu} role="menu" id={`${id}-menu`} aria-labelledby={`${id}-trigger`} onClick={onMenuClick}>
        {children}
      </div>
    </div>
  );

  return (
    <div
      ref={root}
      className={`cl-menu ${className}`.trim()}
      onBlur={(event) => {
        if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget) && !panel.current?.contains(event.relatedTarget)) {
          setOpen(false);
        }
      }}
      onKeyDown={onKeyDown}
    >
      <button
        ref={button}
        type="button"
        className="cl-btn"
        id={`${id}-trigger`}
        data-testid={testId}
        aria-label={label}
        title={label}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? `${id}-menu` : undefined}
        onClick={(event) => open ? setOpen(false) : openMenu(event.detail === 0)}
      >
        {trigger}
      </button>
      {mobile || portal ? <ShellPortal>{actions}</ShellPortal> : actions}
    </div>
  );
}

export function MenuItem({
  onSelect,
  testId,
  disabled,
  keepOpen,
  children,
}: {
  onSelect: () => void;
  testId?: string;
  disabled?: boolean;
  /** A toggle (language, theme) leaves the menu open so the change can be seen and undone. */
  keepOpen?: boolean;
  children: ReactNode;
}) {
  return (
    <button
      className="cl-btn"
      type="button"
      role="menuitem"
      tabIndex={-1}
      data-testid={testId}
      data-keep-open={keepOpen || undefined}
      disabled={disabled}
      onClick={onSelect}
    >
      {children}
    </button>
  );
}

/** The one ⋯ menu a screen keeps for everything beyond its primary and one or two secondary actions. */
export function MoreMenu({ testId, label, children, portal }: { portal?: boolean; testId?: string; label?: string; children: ReactNode }) {
  const th = useI18n().locale === "th";
  return (
    <MenuButton portal={portal} label={label ?? (th ? "เพิ่มเติม" : "More")} testId={testId} trigger={<MoreHorizontal size={16} aria-hidden />}>
      {children}
    </MenuButton>
  );
}
