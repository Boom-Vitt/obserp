import { describe, expect, it } from "vitest";
import { bahtStringToSatang, formatBahtWhole, groupBahtInText } from "../lib/money";

describe("executive money format", () => {
  it("shows whole baht with th-TH separators", () => {
    expect(formatBahtWhole(192_045_000)).toBe("฿1,920,450");
    expect(formatBahtWhole(0)).toBe("฿0");
    expect(formatBahtWhole(149)).toBe("฿1");
    expect(formatBahtWhole(150)).toBe("฿2");
    expect(formatBahtWhole(-150)).toBe("-฿2");
  });

  it("reads kernel baht strings as integer satang", () => {
    expect(bahtStringToSatang("1920450.00")).toBe(192_045_000);
    expect(bahtStringToSatang("248500.5")).toBe(24_850_050);
    expect(bahtStringToSatang("-12.34")).toBe(-1234);
    expect(bahtStringToSatang("12")).toBe(1200);
    expect(bahtStringToSatang("1,000")).toBeNull();
    expect(bahtStringToSatang(undefined)).toBeNull();
  });

  it("groups baht amounts inside AI answers and leaves the rest alone", () => {
    expect(groupBahtInText("ยอดค้าง ฿1920450.00 จาก 3 ใบ")).toBe("ยอดค้าง ฿1,920,450.00 จาก 3 ใบ");
    expect(groupBahtInText("฿1,920,450 แล้ว")).toBe("฿1,920,450 แล้ว");
    expect(groupBahtInText("฿950 และ INV-20261234")).toBe("฿950 และ INV-20261234");
  });
});
