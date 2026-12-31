import { ArrowLeft } from "lucide-react";

/** The one back button of every 3D window (the full-window scene and a module panel over it), top left of its window. */
export default function WorldBackButton({ label, onPress, floating = false }: { label: string; onPress: () => void; floating?: boolean }) {
  return (
    <button
      type="button"
      className={`cl-btn cl-world-back${floating ? " is-floating" : ""}`}
      data-testid="office-back"
      aria-label={label}
      onClick={onPress}
    >
      <ArrowLeft size={15} aria-hidden />
      {label}
    </button>
  );
}
