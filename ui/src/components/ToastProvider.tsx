import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useMemo,
  useState,
  type ReactNode,
} from "react";

type ToastKind = "success" | "info" | "error";

interface ToastEntry {
  id: number;
  title: string;
  kind: ToastKind;
}

interface ToastContextValue {
  pushToast: (title: string, kind?: ToastKind) => void;
}

const ToastContext = createContext<ToastContextValue | null>(null);

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<ToastEntry[]>([]);

  const timers = useRef(new Set<number>());
  useEffect(() => {
    const active = timers.current;
    return () => {
      active.forEach(id => clearTimeout(id));
      active.clear();
    };
  }, []);

  const pushToast = useCallback((title: string, kind: ToastKind = "info") => {
    const id = Date.now() + Math.floor(Math.random() * 1000);
    setToasts((prev) => [...prev.slice(-3), { id, title, kind }]);
    const timer = window.setTimeout(() => {
      timers.current.delete(timer);
      setToasts((prev) => prev.filter((item) => item.id !== id));
    }, 3600);
    timers.current.add(timer);
  }, []);

  const value = useMemo(() => ({ pushToast }), [pushToast]);

  return (
    <ToastContext.Provider value={value}>
      {children}
      {toasts.length > 0 ? (
        <div className="cl-toast-stack" role="status" aria-live="polite">
          {toasts.map((item) => (
            <div key={item.id} className={`cl-toast is-${item.kind}`}>
              <span>{item.title}</span>
            </div>
          ))}
        </div>
      ) : null}
    </ToastContext.Provider>
  );
}

export function useToast() {
  const ctx = useContext(ToastContext);
  if (!ctx) {
    return {
      pushToast: () => undefined,
    };
  }
  return ctx;
}
