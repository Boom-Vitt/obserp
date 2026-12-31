package main

import (
	"testing"

	"github.com/Boom-Vitt/obserp/internal/localai"
)

const threePageText = "--- หน้า 1 ---\nร้านมะลิ\nเลขประจำตัวผู้เสียภาษี 0105551234567\n\n" +
	"--- หน้า 2 ---\nเลขที่ RC-2001\nวันที่ 2026-12-04\n\n" +
	"--- หน้า 3 ---\nยอดก่อนภาษี 1,000.00 บาท\nภาษีมูลค่าเพิ่ม 80.00 บาท\nรวมทั้งสิ้น 1,080.00 บาท"

func TestSplitPagesAndFieldPages(t *testing.T) {
	t.Parallel()
	plain, pages := splitPages(threePageText)
	if len(pages) != 3 || pages[0].n != 1 || pages[2].n != 3 || pageMarker.MatchString(plain) || plain[:len("ร้านมะลิ")] != "ร้านมะลิ" {
		t.Fatalf("split: %q %+v", plain, pages)
	}
	fields, _ := localai.ParseFallbackFields(plain, nil)
	got := fieldPages(fields, pages)
	want := map[string]int{"vendor": 1, "taxId": 1, "documentNumber": 2, "date": 2, "totalSatang": 3}
	for key, n := range want {
		if got[key] != n {
			t.Fatalf("field %s on page %d, want %d: %v", key, got[key], n, got)
		}
	}
	if text, pages := splitPages("ร้านมะลิ\nรวม 10 บาท"); text != "ร้านมะลิ\nรวม 10 บาท" || pages != nil {
		t.Fatalf("unmarked text must pass through: %q %v", text, pages)
	}
	if got := fieldPages(fields, pages[:1]); got != nil {
		t.Fatalf("a single page needs no page numbers: %v", got)
	}
}
