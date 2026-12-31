package datafactory

import "testing"

func TestOCRParserMarkdown(t *testing.T) {
	raw := "<x_0.1><y_0.05>ร้านกาแฟดี<x_0.9><y_0.08><class_Page-header>" +
		"<x_0.1><y_0.2>รวมเงิน 107.00 บาท<x_0.9><y_0.25><class_Text>" +
		"<x_0.1><y_0.3>ภาษีมูลค่าเพิ่ม 7.00<x_0.9><y_0.35><class_Text></s>"
	want := "ร้านกาแฟดี\n\nรวมเงิน 107.00 บาท\n\nภาษีมูลค่าเพิ่ม 7.00"
	if got := ocrParserMarkdown(raw); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if got := ocrParserMarkdown("<x_0><y_0>นําเข้า<x_1><y_1><class_Text>"); got != "นำเข้า" {
		t.Fatalf("sara am not normalised: %q", got)
	}
}
