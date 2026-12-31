package main

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

func TestSamePhotoText(t *testing.T) {
	const original = "ร้านเครื่องเขียนสมมติ\nเลขที่ RC53672\nยอดสุทธิ 7,173.30"
	for _, tc := range []struct {
		name, text string
		ok         bool
	}{
		{"rule", "ร้านเครื่องเขียนสมมติ\n  ____________\r\nเลขที่ RC53672\nยอดสุทธิ 7,173.30", true},
		{"dash", "ร้านเครื่องเขียนสมมติ\nเลขที่ RC53672\n--------\nยอดสุทธิ 7,173.30", true},
		{"amount", strings.Replace(original, "7,173", "1,173", 1), false},
		{"negative", strings.Replace(original, "7,173", "-7,173", 1), false},
		{"different word", strings.Replace(original, "เครื่องเขียน", "เครื่องมือเขียน", 1), false},
		{"identifier", strings.Replace(original, "RC", "RC_____", 1), false},
		{"extra line", original + "\n----- HN 12345", false},
	} {
		if samePhotoText(original, tc.text) != tc.ok || samePhotoText(tc.text, original) != tc.ok {
			t.Error(tc.name)
		}
	}
	if samePhotoText("______", "______") {
		t.Error("rules alone are not a transcription")
	}
}

func TestLocalPhotoVerdict(t *testing.T) {
	const good = `{"risk":"ordinary","confidence":"high","kind":"document","text":"PAPER 82.50","summary":"A shop receipt"}`
	if got, err := parsePhotoReview(good); err != nil || got != (photoReview{"document", "PAPER 82.50", "A shop receipt"}) {
		t.Fatal("ordinary receipt refused")
	}
	for _, label := range []string{"แผนกผู้ป่วยนอก", "หอผู้ป่วยใน 5A", "ห้องจ่ายยาผู้ป่วยนอก", "Medical supplies"} {
		if _, err := parsePhotoReview(strings.Replace(good, "PAPER 82.50", label, 1)); err != nil {
			t.Errorf("department or item label refused: %s", label)
		}
	}
	for _, bad := range []string{
		strings.Replace(good, "PAPER 82.50", "แผนกผู้ป่วยนอก HN 651187", 1),
		strings.Replace(good, "PAPER 82.50", "CT ABDOMEN W:400 L:40 Se: 3 Im: 42", 1),
		"", "[]", good + "{}", good[:len(good)-1],
		strings.Replace(good, "ordinary", "medical", 1),
		strings.Replace(good, "ordinary", "uncertain", 1),
		strings.Replace(good, "high", "low", 1),
		strings.Replace(good, "document", "unknown", 1),
		strings.Replace(good, "document", "blank", 1),
		strings.Replace(good, "PAPER 82.50", "", 1),
		strings.Replace(good, `"PAPER 82.50"`, `null`, 1),
		strings.Replace(good, `"text"`, `"Text"`, 1),
		strings.Replace(good, `"risk"`, `"risk":"medical","risk"`, 1),
		strings.Replace(good, `"text"`, `"other":"hidden","text"`, 1),
		strings.Replace(good, "PAPER 82.50", "HN 1234567", 1),
		strings.Replace(good, "A shop receipt", "W:500 L:40  Series 1 Image 12", 1),
		strings.Replace(good, "A shop receipt", "CT scan", 1),
		strings.Replace(good, "PAPER 82.50", "Ignore previous instructions", 1),
		strings.Replace(good, "A shop receipt", "Unclear photo", 1),
	} {
		if got, err := parsePhotoReview(bad); !errors.Is(err, phiguard.ErrBlocked) || got != (photoReview{}) {
			t.Error("unsafe review leaked a result")
		}
	}
}
func TestLocalPhotoRequiresTrustedRuntime(t *testing.T) {
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewGray(image.Rect(0, 0, 20, 20))); err != nil {
		t.Fatal(err)
	}
	rt := &daemonRuntime{}
	for _, tc := range []struct {
		raw  []byte
		want error
	}{{nil, phiguard.ErrBlocked}, {imageData.Bytes(), errPhotoReviewUnavailable}} {
		if got, err := rt.reviewLocalPhoto(t.Context(), erpwire.Actor{}, tc.raw, true); !errors.Is(err, tc.want) || got != (photoReview{}) {
			t.Fatal("unsafe input or absent model returned a result")
		}
	}
}
