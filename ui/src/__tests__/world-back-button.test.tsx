import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import WorldBackButton from "../components/WorldBackButton";

describe("WorldBackButton", () => {
  it("shows a labelled button in the full-window scene and in a module panel", () => {
    for (const [label, floating] of [["ปิดมุมมอง 3 มิติ", true], ["กลับโรงพยาบาล", false]] as const) {
      const html = renderToStaticMarkup(<WorldBackButton label={label} floating={floating} onPress={() => {}} />);
      expect(html).toContain('data-testid="office-back"');
      expect(html).toContain(`aria-label="${label}"`);
      expect(html.includes("is-floating")).toBe(floating);
    }
  });

  it("pressing it runs the close action", () => {
    const onPress = vi.fn();
    const el = WorldBackButton({ label: "กลับโรงพยาบาล", onPress });
    el.props.onClick();
    expect(onPress).toHaveBeenCalledTimes(1);
  });
});
