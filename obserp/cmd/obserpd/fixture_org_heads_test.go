package main

import (
	"testing"
)

// The org chart names each department's head the way the seed does: the holder of the department's first position.
func TestHospitalFixtureOrgUnitsNameTheirHead(t *testing.T) {
	s := newMemoryERPStoreForPack(newMemoryAuthStore("x"), "", fixturePackHospital)
	head := map[string]any{}
	for _, r := range s.tables["org_units"] {
		head[r["name"].(string)] = r["manager_name"]
	}
	for dept, want := range map[string]string{
		"แผนกฉุกเฉิน":    "คุณชาตรี ฉุกเฉิน",     // ER Head Nurse holds the first ER position
		"เภสัชกรรม":      "คุณเภสัช ยาถูกต้อง",   // Chief Pharmacist
		"ฝ่ายการพยาบาล":  "คุณสุนันทา การพยาบาล", // Director of Nursing
		"แผนกผู้ป่วยนอก": "",                     // nobody holds OPD Head Nurse: no head, "—" stays
	} {
		if head[dept] != want {
			t.Errorf("head of %s = %q, want %q", dept, head[dept], want)
		}
	}
}
