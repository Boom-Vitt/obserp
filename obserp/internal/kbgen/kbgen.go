// Package kbgen makes synthetic hospital knowledge-base articles from templates, for scale tests and
// demo seeds. Doc(seed, i) depends only on its arguments, so any count n is the first n of the same
// stream and a store can be grown without regenerating it. No model, no patients, no personal names,
// no ID-like numbers: a document number is a topic code plus a version.
package kbgen

import (
	"fmt"
	"math/rand"
	"strings"
)

// Article is one document. Branch is 1..Branches; near-duplicates share Topic and differ in branch, year or version.
type Article struct {
	Title, Category, Body, Lang string
	Tags                        []string
	Topic, Branch, Year, Version int
}

const Branches = 10

type topic struct{ th, en, cat string }

var topics = []topic{
	{"การล้างมือห้าจังหวะ", "five-moment hand hygiene", "ควบคุมการติดเชื้อ"},
	{"การจัดเก็บยาความเสี่ยงสูง", "high-alert medication storage", "เภสัชกรรม"},
	{"การซ้อมอพยพหนีไฟ", "fire evacuation drill", "ความปลอดภัย"},
	{"การทำให้ปราศจากเชื้อของเครื่องมือ", "instrument sterilization", "ห้องผ่าตัด"},
	{"การคัดแยกขยะติดเชื้อ", "infectious waste segregation", "สิ่งแวดล้อม"},
	{"การรับส่งเวรพยาบาล", "nursing shift handover", "การพยาบาล"},
	{"การเบิกจ่ายวัสดุการแพทย์", "medical supply requisition", "พัสดุ"},
	{"การสอบเทียบเครื่องมือแพทย์", "medical device calibration", "วิศวกรรม"},
	{"การจัดการตู้เย็นเก็บวัคซีน", "vaccine refrigerator monitoring", "เภสัชกรรม"},
	{"การรายงานอุบัติการณ์", "incident reporting", "คุณภาพ"},
	{"การทำความสะอาดห้องแยกโรค", "isolation room cleaning", "แม่บ้าน"},
	{"การสำรองไฟฟ้าฉุกเฉิน", "emergency power backup", "วิศวกรรม"},
	{"การขนส่งสิ่งส่งตรวจ", "specimen transport", "ห้องปฏิบัติการ"},
	{"การเตรียมรถฉุกเฉิน", "crash cart check", "ห้องฉุกเฉิน"},
	{"การสำรองข้อมูลระบบสารสนเทศ", "information system backup", "สารสนเทศ"},
	{"การขอลาและสลับเวร", "leave and shift swap", "บุคคล"},
	{"การเบิกค่าเดินทางอบรม", "training travel claim", "การเงิน"},
	{"การจัดการผ้าเปื้อน", "soiled linen handling", "ซักฟอก"},
	{"การควบคุมอาหารเฉพาะโรค", "therapeutic diet control", "โภชนาการ"},
	{"การเคลื่อนย้ายผู้ป่วยภายใน", "internal patient transfer", "เวรเปล"},
	{"การตรวจรับยาจากผู้ขาย", "pharmacy goods receipt", "เภสัชกรรม"},
	{"การจัดการสารเคมีหก", "chemical spill response", "ความปลอดภัย"},
	{"การเฝ้าระวังเชื้อดื้อยา", "drug-resistant organism surveillance", "ควบคุมการติดเชื้อ"},
	{"การนัดหมายผู้ป่วยนอก", "outpatient appointment booking", "ผู้ป่วยนอก"},
	{"การตรวจสอบสิทธิการรักษา", "coverage eligibility check", "การเงิน"},
}

var thSteps = []string{
	"ผู้รับผิดชอบตรวจสอบรายการทุกต้นเวรและลงบันทึกในแบบฟอร์มของหน่วยงาน",
	"หากพบความผิดปกติให้แจ้งหัวหน้าหน่วยงานภายในสามสิบนาที",
	"หัวหน้าหน่วยงานทบทวนบันทึกทุกสัปดาห์และส่งสรุปให้ฝ่ายคุณภาพ",
	"ใช้อุปกรณ์ป้องกันตนเองตามระดับความเสี่ยงของงานทุกครั้ง",
	"เก็บเอกสารประกอบไว้อย่างน้อยหนึ่งปีตามระบบเอกสารคุณภาพ",
	"เจ้าหน้าที่ใหม่ต้องผ่านการสอนงานก่อนปฏิบัติจริง",
	"ติดป้ายชี้บ่งให้ชัดเจนและตรวจวันหมดอายุก่อนใช้งาน",
	"กรณีระบบขัดข้องให้ใช้แบบฟอร์มกระดาษสำรองแล้วบันทึกย้อนหลัง",
	"ประสานงานกับหน่วยงานที่เกี่ยวข้องผ่านศูนย์ประสานงานของสาขา",
	"ทบทวนขั้นตอนนี้หลังเกิดอุบัติการณ์ทุกครั้ง",
}

var enSteps = []string{
	"The duty lead checks the list at the start of every shift and records it on the unit form.",
	"Report any deviation to the unit head within thirty minutes.",
	"The unit head reviews the log weekly and sends a summary to the quality office.",
	"Wear protective equipment that matches the task risk level.",
	"Keep supporting records for at least one year in the document control system.",
	"New staff complete supervised training before working alone.",
	"Label items clearly and check expiry dates before use.",
	"If the system is down, use the paper fallback form and enter it later.",
	"Coordinate with other units through the branch coordination desk.",
	"Review this procedure after every reported incident.",
}

// Doc returns article i (0-based) of the stream for seed. About one in five is English.
func Doc(seed int64, i int) Article {
	r := rand.New(rand.NewSource(seed*1_000_003 + int64(i)))
	tp := r.Intn(len(topics))
	t := topics[tp]
	d := Article{Topic: tp, Branch: 1 + r.Intn(Branches), Year: 2565 + r.Intn(5), Version: 1 + r.Intn(4), Category: t.cat}
	en := r.Intn(5) == 0
	steps := thSteps
	if en {
		d.Lang, steps = "en", enSteps
		d.Title = fmt.Sprintf("%s procedure, branch %d, %d edition v%d", t.en, d.Branch, d.Year-543, d.Version)
	} else {
		d.Lang = "th"
		d.Title = fmt.Sprintf("ระเบียบ%s สาขา %d ฉบับปี %d ครั้งที่ %d", t.th, d.Branch, d.Year, d.Version)
	}
	var b strings.Builder
	if en {
		fmt.Fprintf(&b, "## Purpose\nThis procedure sets out %s for branch %d from %d (revision %d).\n\n## Steps\n", t.en, d.Branch, d.Year-543, d.Version)
	} else {
		fmt.Fprintf(&b, "## วัตถุประสงค์\nระเบียบนี้กำหนดแนวทาง%sของสาขา %d มีผลตั้งแต่ปี %d แก้ไขครั้งที่ %d\n\n## ขั้นตอน\n", t.th, d.Branch, d.Year, d.Version)
	}
	for _, k := range r.Perm(len(steps))[:4+r.Intn(4)] {
		fmt.Fprintf(&b, "- %s\n", steps[k])
	}
	if en {
		fmt.Fprintf(&b, "\n## Revision\nRevision %d replaces revision %d; frequency is every %d days.\n", d.Version, d.Version-1, 7*(1+r.Intn(8)))
	} else {
		fmt.Fprintf(&b, "\n## การแก้ไข\nฉบับนี้แทนฉบับครั้งที่ %d ความถี่การตรวจทุก %d วัน\n", d.Version-1, 7*(1+r.Intn(8)))
	}
	d.Body = b.String()
	d.Tags = []string{t.cat, fmt.Sprintf("สาขา %d", d.Branch), fmt.Sprintf("ปี %d", d.Year)}
	return d
}
