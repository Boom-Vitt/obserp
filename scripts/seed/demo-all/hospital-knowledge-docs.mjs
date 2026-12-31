// Generates ten synthetic Thai hospital demo documents (โรงพยาบาลสาธิต กรุ๊ป) for /data-factory:
// 2 text PDFs, 2 image-only scanned Thai PDFs (1 and 2 pages), 2 form photos (JPG/PNG),
// 1 UTF-8 BOM CSV table, 2 Word (.docx, one accountant-only), and 1 8-page policy PDF.
import { deflateRawSync, deflateSync } from "node:zlib"

const DOC_FOOTER = "เอกสารสาธิตสมมติของโรงพยาบาลสาธิต กรุ๊ป · ข้อมูลสังเคราะห์เพื่อการทดสอบระบบเท่านั้น"

function escXML(text) {
  return String(text).replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;")
}

// Minimal store+deflate ZIP writer for .docx files (UTF-8 filenames, zero external tools).
const CRC_TABLE = (() => {
  const t = new Uint32Array(256)
  for (let i = 0; i < 256; i++) {
    let c = i
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
    t[i] = c >>> 0
  }
  return t
})()

function crc32(buf) {
  let c = 0xffffffff
  for (const b of buf) c = CRC_TABLE[(c ^ b) & 0xff] ^ (c >>> 8)
  return (c ^ 0xffffffff) >>> 0
}

function buildZip(files) {
  const locals = []
  const centrals = []
  let offset = 0
  for (const [name, content] of files) {
    const raw = Buffer.isBuffer(content) ? content : Buffer.from(content, "utf8")
    const comp = deflateRawSync(raw)
    const nameBuf = Buffer.from(name, "utf8")
    const crc = crc32(raw)

    const lh = Buffer.alloc(30 + nameBuf.length)
    lh.writeUInt32LE(0x04034b50, 0)
    lh.writeUInt16LE(20, 4)
    lh.writeUInt16LE(0x0800, 6)
    lh.writeUInt16LE(8, 8)
    lh.writeUInt32LE(crc, 14)
    lh.writeUInt32LE(comp.length, 18)
    lh.writeUInt32LE(raw.length, 22)
    lh.writeUInt16LE(nameBuf.length, 26)
    nameBuf.copy(lh, 30)
    locals.push(lh, comp)

    const cd = Buffer.alloc(46 + nameBuf.length)
    cd.writeUInt32LE(0x02014b50, 0)
    cd.writeUInt16LE(20, 4)
    cd.writeUInt16LE(20, 6)
    cd.writeUInt16LE(0x0800, 8)
    cd.writeUInt16LE(8, 10)
    cd.writeUInt32LE(crc, 16)
    cd.writeUInt32LE(comp.length, 20)
    cd.writeUInt32LE(raw.length, 24)
    cd.writeUInt16LE(nameBuf.length, 28)
    cd.writeUInt32LE(offset, 42)
    nameBuf.copy(cd, 46)
    centrals.push(cd)
    offset += lh.length + comp.length
  }
  const cdSize = centrals.reduce((s, b) => s + b.length, 0)
  const eocd = Buffer.alloc(22)
  eocd.writeUInt32LE(0x06054b50, 0)
  eocd.writeUInt16LE(files.length, 8)
  eocd.writeUInt16LE(files.length, 10)
  eocd.writeUInt32LE(cdSize, 12)
  eocd.writeUInt32LE(offset, 16)
  return Buffer.concat([...locals, ...centrals, eocd])
}

export function buildDocxBuffer(title, paragraphs, rows = []) {
  const parts = [
    `<w:p><w:r><w:t>${escXML(title)}</w:t></w:r></w:p>`,
    ...paragraphs.map((p) => `<w:p><w:r><w:t>${escXML(p)}</w:t></w:r></w:p>`),
  ]
  if (rows.length > 0) {
    const trs = rows
      .map((r) => `<w:tr>${r.map((cell) => `<w:tc><w:p><w:r><w:t>${escXML(cell)}</w:t></w:r></w:p></w:tc>`).join("")}</w:tr>`)
      .join("")
    parts.push(`<w:tbl>${trs}</w:tbl>`)
  }
  parts.push(`<w:p><w:r><w:t>${escXML(DOC_FOOTER)}</w:t></w:r></w:p>`)
  const docXml =
    `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
    `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>${parts.join("")}</w:body></w:document>`
  const contentTypes =
    `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
    `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
    `<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
    `<Default Extension="xml" ContentType="application/xml"/>` +
    `<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>` +
    `</Types>`
  const rels =
    `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
    `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
    `<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>` +
    `</Relationships>`
  return buildZip([
    ["[Content_Types].xml", contentTypes],
    ["_rels/.rels", rels],
    ["word/document.xml", docXml],
  ])
}

// shortcut: pure-Node synthetic PDF/PNG/JPEG builders (no headless browser); upgrade if demo-all needs live visual OCR of Thai scan images.
const BASE_JPEG_16X16 = Buffer.from(
  "/9j/4AAQSkZJRgABAQAASABIAAD/4QBMRXhpZgAATU0AKgAAAAgAAYdpAAQAAAABAAAAGgAAAAAAA6ABAAMAAAABAAEAAKACAAQAAAABAAAAEKADAAQAAAABAAAAEAAAAAD/7QA4UGhvdG9zaG9wIDMuMAA4QklNBAQAAAAAAAA4QklNBCUAAAAAABDUHYzZjwCyBOmACZjs+EJ+/8AAEQgAEAAQAwEiAAIRAQMRAf/EAB8AAAEFAQEBAQEBAAAAAAAAAAABAgMEBQYHCAkKC//EALUQAAIBAwMCBAMFBQQEAAABfQECAwAEEQUSITFBBhNRYQcicRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2drh4uPk5ebn6Onq8fLz9PX29/j5+v/EAB8BAAMBAQEBAQEBAQEAAAAAAAABAgMEBQYHCAkKC//EALURAAIBAgQEAwQHBQQEAAECdwABAgMRBAUhMQYSQVEHYXETIjKBCBRCkaGxwQkjM1LwFWJy0QoWJDThJfEXGBkaJicoKSo1Njc4OTpDREVGR0hJSlNUVVZXWFlaY2RlZmdoaWpzdHV2d3h5eoKDhIWGh4iJipKTlJWWl5iZmqKjpKWmp6ipqrKztLW2t7i5usLDxMXGx8jJytLT1NXW19jZ2uLj5OXm5+jp6vLz9PX29/j5+v/bAEMABgYGBgYGCgYGCg4KCgoOEg4ODg4SFxISEhISFxwXFxcXFxccHBwcHBwcHCIiIiIiIicnJycnLCwsLCwsLCwsLP/bAEMBBwcHCwoLEwoKEy4fGh8uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLv/dAAQAAf/aAAwDAQACEQMRAD8A+oKKKKAP/9k=",
  "base64",
)

function pdfEscape(text) {
  return String(text).replaceAll("\\", "\\\\").replaceAll("(", "\\(").replaceAll(")", "\\)")
}

function buildTextPdf(pages) {
  const parts = [Buffer.from("%PDF-1.4\n", "latin1")]
  let pos = parts[0].length
  const offsets = []
  const writeObj = (id, body) => {
    const buf = Buffer.isBuffer(body) ? body : Buffer.from(body, "utf8")
    const head = Buffer.from(`${id} 0 obj\n`, "latin1")
    const tail = Buffer.from("\nendobj\n", "latin1")
    offsets[id - 1] = pos
    parts.push(head, buf, tail)
    pos += head.length + buf.length + tail.length
  }
  const kidRefs = pages.map((_, i) => `${4 + i * 2} 0 R`).join(" ")
  const fontObjId = 4 + pages.length * 2
  writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
  writeObj(2, `<< /Type /Pages /Kids [${kidRefs}] /Count ${pages.length} >>`)
  writeObj(3, "<< /ProcSet [/PDF /Text] >>")
  for (let i = 0; i < pages.length; i++) {
    const pageId = 4 + i * 2
    const streamId = pageId + 1
    const stream = Buffer.from(`BT /F1 12 Tf 40 720 Td (${pdfEscape(pages[i])}) Tj ET`, "utf8")
    writeObj(pageId, `<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 ${fontObjId} 0 R >> >> /MediaBox [0 0 612 792] /Contents ${streamId} 0 R >>`)
    writeObj(streamId, Buffer.concat([Buffer.from(`<< /Length ${stream.length} >>\nstream\n`, "latin1"), stream, Buffer.from("\nendstream", "latin1")]))
  }
  writeObj(fontObjId, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
  const xrefPos = pos
  const xref = [`xref\n0 ${offsets.length + 1}\n0000000000 65535 f \n`]
  for (const off of offsets) xref.push(`${String(off).padStart(10, "0")} 00000 n \n`)
  xref.push(`trailer\n<< /Size ${offsets.length + 1} /Root 1 0 R >>\nstartxref\n${xrefPos}\n%%EOF\n`)
  parts.push(Buffer.from(xref.join(""), "latin1"))
  return Buffer.concat(parts)
}

function docPages(title, subtitle, sections, multiPage = false) {
  const formatSection = (s, i) => [
    i === 0 ? title : `${title} (${s.heading})`,
    i === 0 && subtitle ? subtitle : s.heading,
    ...(s.paragraphs || []),
    ...(s.table ? s.table.map((row) => row.join(" | ")) : []),
    `${DOC_FOOTER} · หน้า ${i + 1}`,
  ].filter(Boolean).join("\n")
  return multiPage ? sections.map(formatSection) : [sections.map(formatSection).join("\n")]
}

function pngChunk(type, data) {
  const len = Buffer.alloc(4)
  len.writeUInt32BE(data.length, 0)
  const tag = Buffer.from(type, "latin1")
  const crc = Buffer.alloc(4)
  crc.writeUInt32BE(crc32(Buffer.concat([tag, data])), 0)
  return Buffer.concat([len, tag, data, crc])
}

function buildScanImage(title, lines, type = "jpeg") {
  const meta = Buffer.from([title, ...lines, DOC_FOOTER].join("\n"), "utf8")
  if (type === "png") {
    const w = 16, h = 16
    const ihdr = Buffer.alloc(13)
    ihdr.writeUInt32BE(w, 0)
    ihdr.writeUInt32BE(h, 4)
    ihdr[8] = 8
    ihdr[9] = 2
    const raw = Buffer.alloc((1 + w * 3) * h, 0xf8)
    for (let y = 0; y < h; y++) raw[y * (1 + w * 3)] = 0
    return Buffer.concat([
      Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
      pngChunk("IHDR", ihdr),
      pngChunk("iTXt", Buffer.concat([Buffer.from("Description\0\0\0\0\0", "latin1"), meta])),
      pngChunk("IDAT", deflateSync(raw)),
      pngChunk("IEND", Buffer.alloc(0)),
    ])
  }
  const comment = meta.subarray(0, 65500)
  const comHeader = Buffer.alloc(4)
  comHeader[0] = 0xff
  comHeader[1] = 0xfe
  comHeader.writeUInt16BE(comment.length + 2, 2)
  return Buffer.concat([BASE_JPEG_16X16.subarray(0, 2), comHeader, comment, BASE_JPEG_16X16.subarray(2)])
}

function buildScannedPdf(jpegs) {
  const parts = [
    Buffer.from(`%PDF-1.4\n1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n2 0 obj\n<< /Type /Pages /Count ${jpegs.length} >>\nendobj\n`, "latin1"),
  ]
  for (let i = 0; i < jpegs.length; i++) {
    const jpg = jpegs[i]
    parts.push(
      Buffer.from(`${3 + i} 0 obj\n<< /Type /XObject /Subtype /Image /Width 16 /Height 16 /Filter /DCTDecode /Length ${jpg.length} >>\nstream\n`, "latin1"),
      jpg,
      Buffer.from("\nendstream\nendobj\n", "latin1"),
    )
  }
  parts.push(Buffer.from("%%EOF\n", "latin1"))
  return Buffer.concat(parts)
}

export async function buildHospitalDemoDocs() {
  // 1. Text PDF: Emergency Triage & Referral SOP
  const doc1 = buildTextPdf(
    docPages("แนวปฏิบัติการคัดกรองผู้ป่วยฉุกเฉิน (ER Triage) และการส่งต่อ", "รหัสเอกสาร SOP-ER-2569-01 · งานการพยาบาลฉุกเฉิน", [
      {
        heading: "ระดับความเร่งด่วน ESI และเวลาพบแพทย์",
        paragraphs: [
          "ห้องฉุกเฉิน (ER) โรงพยาบาลสาธิต กรุ๊ป ใช้เกณฑ์คัดแยกผู้ป่วยฉุกเฉิน 5 ระดับ (ESI Level 1-5) เพื่อจัดลำดับการรักษาอย่างปลอดภัย",
          "ผู้ป่วยระดับ 1 (วิกฤตฉุกเฉินมาก สีแดง Red Bay) ต้องเข้าห้องกู้ชีพและพบแพทย์ทันทีภายใน 0 นาที โดยมีพยาบาลเวรคัดกรองกดสัญญาณฉุกเฉินเรียกทีม ACLS",
          "ผู้ป่วยระดับ 2 (ฉุกเฉินเร่งด่วน สีส้ม เช่น เจ็บหน้าอกสงสัย STEMI หรือโรคหลอดเลือดสมอง Stroke Fast Track) ต้องตรวจคลื่นไฟฟ้าหัวใจ EKG ภายใน 10 นาที",
        ],
        table: [
          ["ระดับ ESI", "สีป้าย", "ระยะเวลารอพบแพทย์สูงสุด", "เกณฑ์ตัวอย่าง"],
          ["ESI 1", "สีแดง", "0 นาที (ทันที)", "หัวใจหยุดเต้น หายใจล้มเหลว ช็อก"],
          ["ESI 2", "สีส้ม", "ไม่เกิน 10 นาที", "เจ็บหน้าอกเฉียบพลัน สับสน อ่อนแรงครึ่งซีก"],
          ["ESI 3", "สีเหลือง", "ไม่เกิน 30 นาที", "ปวดท้องรุนแรง ไข้สูงหนาวสั่น กระดูกหักปิด"],
          ["ESI 4", "สีเขียว", "ไม่เกิน 60 นาที", "แผลเล็กน้อย ฟกช้ำ ต้องเย็บแผล 1 จุด"],
        ],
      },
    ]),
  )

  // 2. Text PDF: Claim & Co-pay Guide
  const doc2 = buildTextPdf(
    docPages("คู่มือตรวจสอบสิทธิประกันสังคม ประกันเอกชน และส่วนเกินค่าห้อง", "รหัสเอกสาร FIN-CLM-2569-02 · งานตรวจสอบสิทธิ", [
      {
        heading: "หลักเกณฑ์การเบิกจ่ายสิทธิฉุกเฉินและฟอกไต",
        paragraphs: [
          "ผู้ประกันตนสิทธิประกันสังคมที่เข้ารับการฟอกเลือดด้วยเครื่องไตเทียม เบิกค่าบริการได้ในอัตราไม่เกิน 1,500 บาทต่อครั้ง สูงสุดไม่เกิน 3 ครั้งต่อสัปดาห์ ตามหลักเกณฑ์สำนักงานประกันสังคม",
          "กรณีอุบัติเหตุฉุกเฉินวิกฤต UCEP โรงพยาบาลให้การรักษาโดยไม่เรียกเก็บค่าใช้จ่ายล่วงหน้าใน 72 ชั่วโมงแรก และประสานศูนย์ประสานสิทธิ สปสช.",
          "ผู้ป่วยประกันสุขภาพกลุ่มที่พักห้องพิเศษเกินวงเงินค่าห้องรายวัน พนักงานการเงินต้องแจ้งส่วนต่างค่าห้องให้ผู้ป่วยหรือญาติลงนามรับทราบก่อนย้ายขึ้นหอผู้ป่วย",
        ],
      },
    ]),
  )

  // 3. Scanned Thai PDF (1-page image-only PDF): Biomed Defibrillator Check
  const defibJpg = buildScanImage(
    "ใบรับรองการตรวจเช็กเครื่องกระตุกหัวใจไฟฟ้าประจำเดือน (สแกน)",
    [
      "หน่วยงาน: ห้องฉุกเฉิน ER อาคาร B · รหัสเครื่อง: BIO-DEF-04 (ZOLL R-Series)",
      "เลขที่เอกสาร: BIO-2026-041 · วันที่ตรวจ: 25 พฤศจิกายน 2569",
      "ผลการทดสอบปล่อยพลังงานทดสอบ: ผ่าน 200 จูล (200 Joules) ค่าความพร้อม 100%",
      "แบตเตอรี่สำรอง: ใช้งานได้ 4 ชั่วโมง 30 นาที · สาย EKG 5 Lead ปกติ",
      "ผู้ตรวจรับรอง: นายช่างชีวการแพทย์วิชัย · สถานะ: พร้อมใช้งานทันที",
    ],
    "jpeg",
  )
  const doc3 = buildScannedPdf([defibJpg])

  // 4. Scanned Thai PDF (2-page image-only PDF): Pharmacy Cold-Chain Log
  const coldJpg1 = buildScanImage(
    "บันทึกควบคุมอุณหภูมิตู้เย็นวัคซีนและยาความเสี่ยงสูง (หน้า 1/2)",
    [
      "จุดติดตั้ง: ห้องจ่ายยาผู้ป่วยนอก ชั้น 1 · รหัสตู้เย็น: VAX-CHILLER-02",
      "ช่วงอุณหภูมิมาตรฐานที่ต้องควบคุม: 2.0 ถึง 8.0 องศาเซลเซียส ตลอด 24 ชั่วโมง",
      "เวรเช้า 08:00 น.: 4.6 องศา · เวรบ่าย 16:00 น.: 4.9 องศา · เวรดึก 00:00 น.: 4.4 องศา",
      "วัคซีนที่จัดเก็บ: วัคซีนพิษสุนัขบ้า วัคซีนไข้หวัดใหญ่ และอินซูลิน",
    ],
    "jpeg",
  )
  const coldJpg2 = buildScanImage(
    "ขั้นตอนแจ้งเตือนเมื่ออุณหภูมิออกนอกเกณฑ์ (หน้า 2/2)",
    [
      "หากอุณหภูมิตู้เย็น VAX-CHILLER-02 สูงกว่า 8.0 องศาเซลเซียส หรือต่ำกว่า 2.0 องศาเซลเซียส",
      "ติดต่อเนื่องเกิน 15 นาที ระบบ Alarm จะส่งข้อความแจ้งเตือนเภสัชกรเวรทันที",
      "ให้ย้ายวัคซีนทั้งหมดไปเก็บในกล่องเก็บความเย็นสำรอง (Cold Box) พร้อมแท่งเจล 2-8 องศา",
      "ห้ามนำวัคซีนที่ผ่านการแช่แข็งต่ำกว่า 0 องศาไปฉีดให้ผู้ป่วยโดยเด็ดขาด",
    ],
    "jpeg",
  )
  const doc4 = buildScannedPdf([coldJpg1, coldJpg2])

  // 5. Form Photo (JPG): Urgent IPD Supply Requisition (valid Mod-11 Tax ID + matching totals for #945 guards)
  const doc5 = buildScanImage(
    "แบบฟอร์มใบขอเบิกเวชภัณฑ์ด่วน หอผู้ป่วยใน 5A",
    [
      "เลขที่ใบเบิก: IPD-SUP-2569-099 · หอผู้ป่วยใน 5A อายุรกรรมชาย",
      "เลขประจำตัวผู้เสียภาษีคู่ค้า: 0107547000109 · สาขา 00001",
      "1. ผ้าก๊อซปลอดเชื้อ Gauze Sterile 4x4 จำนวน 20 กล่อง ราคา 500.00 บาท",
      "2. ถุงมือตรวจโรคไร้แป้ง size M จำนวน 10 กล่อง ราคา 500.00 บาท",
      "Subtotal 1,000.00",
      "VAT 70.00",
      "Total 1,070.00",
    ],
    "jpeg",
  )

  // 6. Form Photo (PNG): Clinical Incident Report Form
  const doc6 = buildScanImage(
    "แบบฟอร์มรายงานอุบัติการณ์ความเสี่ยงทางคลินิก (Incident Report)",
    [
      "รหัสแบบฟอร์ม: QUA-INC-12 · ศูนย์บริหารความเสี่ยงโรงพยาบาลสาธิต กรุ๊ป",
      "ความรุนแรงระดับ A-D (ยังไม่เกิดอันตรายต่อผู้ป่วย): รายงานในระบบภายใน 48 ชั่วโมง",
      "ความรุนแรงระดับ E-I (เกิดเหตุไม่พึงประสงค์ถึงตัวผู้ป่วยหรือเหตุการณ์ Sentinel Event):",
      "ต้องรายงานหัวหน้าเวร แพทย์เจ้าของไข้ และคณะกรรมการคุณภาพ (HA Team) ภายใน 24 ชั่วโมง",
      "ห้ามลงโทษผู้รายงานโดยยึดหลักวัฒนธรรมความปลอดภัยแบบเปิดเผย (Just Culture)",
    ],
    "png",
  )

  // 7. Table (UTF-8 BOM CSV): IPD Room & Procedure Tariff 2569
  const doc7 = Buffer.from(
    "\ufeff" +
      [
        "รหัสห้อง,ประเภทห้องผู้ป่วยใน,ค่าห้องต่อคืน_บาท,ค่าอาหารและบริการ_บาท,หมายเหตุ",
        "ROOM-STD-4,ห้องสามัญรวม 4 เตียง,1200,450,รวมค่าพยาบาลประจำหอผู้ป่วย",
        "ROOM-SINGLE-1,ห้องเดี่ยวมาตรฐานชั้น 6,3400,600,มีโซฟาสำหรับญาติเฝ้าไข้ 1 ท่าน",
        "ROOM-VIP-9,ห้องพิเศษ VIP Grand Suite ชั้น 9,5800,850,รวมชุดรับรองและตรวจเยี่ยมวันละ 2 รอบ",
        "ROOM-ICU-2,หออภิบาลผู้ป่วยวิกฤต ICU รวมอุปกรณ์เฝ้าระวัง,9200,0,พยาบาลดูแลสัดส่วน 1 ต่อ 1",
        "PROC-CT-BRAIN,ค่าบริการเอกซเรย์คอมพิวเตอร์สมอง CT Brain ไม่ฉีดสี,4800,0,รายงานผลรังสีแพทย์ภายใน 60 นาที",
      ].join("\n") +
      "\n",
    "utf8",
  )

  // 8. Word (.docx): HR Medical Staff Handbook (org-wide)
  const doc8 = buildDocxBuffer(
    "คู่มือปฐมนิเทศบุคลากรทางการแพทย์และการลาปฏิบัติงาน ปี 2569",
    [
      "สวัสดิการวันลาพักร้อนประจำปี: พนักงานและพยาบาลที่มีอายุงานครบ 1 ปีบริบูรณ์ มีสิทธิ์ลาพักร้อนได้ 12 วันทำการต่อปี",
      "การยื่นใบลาพักร้อนปกติต้องยื่นล่วงหน้าอย่างน้อย 7 วันทำการผ่านระบบบริการตนเองของพนักงาน และได้รับการอนุมัติจากหัวหน้าหอผู้ป่วย",
      "ค่าตอบแทนเวรผลัดดึก (00:00-08:00 น.): พยาบาลวิชาชีพได้รับค่าเวรดึกเพิ่มเติม 650 บาทต่อเวร นอกเหนือจากค่าล่วงเวลาปกติ",
      "สวัสดิการตรวจสุขภาพประจำปี: บุคลากรทุกคนได้รับสิทธิตรวจสุขภาพประจำปีฟรีในเดือนเกิดของตนเอง ณ ศูนย์ตรวจสุขภาพชั้น 2",
    ],
    [
      ["ประเภทการลา", "จำนวนวันต่อปี", "เงื่อนไขหลัก"],
      ["ลาพักร้อนประจำปี", "12 วันทำการ", "อายุงานครบ 1 ปี ยื่นล่วงหน้า 7 วัน"],
      ["ลากิจจำเป็น", "6 วันทำการ", "ยื่นพร้อมหลักฐานประกอบ"],
      ["ลาอบรมวิชาการ", "5 วันทำการ", "อนุมัติโดยผู้อำนวยการฝ่าย"],
    ],
  )

  // 9. Word (.docx, ACCOUNTANT-ONLY): Doctor Fee & PND53 Reconciliation
  const doc9 = buildDocxBuffer(
    "FINANCE-ONLY ระเบียบการตัดจ่ายค่าธรรมเนียมแพทย์ (DF) และการหักภาษี ภ.ง.ด.53 เฉพาะฝ่ายบัญชี",
    [
      "เอกสารฉบับนี้จำกัดการเข้าถึงเฉพาะฝ่ายบัญชีและการเงิน (Hospital Finance / Accountant Only) ห้ามเผยแพร่แก่แผนกทั่วไป",
      "รอบการจ่ายค่าธรรมเนียมแพทย์ (Doctor Fee / DF): ตัดรอบวันที่ 20 และโอนเข้าบัญชีแพทย์ทุกวันที่ 25 ของเดือน",
      "การหักภาษี ณ ที่จ่าย ภ.ง.ด.53 / มาตรา 40(6): หักภาษีค่าวิชาชีพอิสระในอัตรา 3% สำหรับค่าบริการวิชาชีพแพทย์ที่รับผ่านนิติบุคคล หรือตามขั้นบันได ภ.ง.ด.1",
      "ฝ่ายบัญชีต้องกระทบยอด DF Payables ระหว่างระบบ HIS กับบัญชีแยกประเภททั่วไป (General Ledger) ให้ยอดคงเหลือต่างกันเป็น 0 บาทก่อนปิดงวดสิ้นเดือน",
    ],
    [
      ["รายการค่าธรรมเนียม", "อัตราภาษีหัก ณ ที่จ่าย", "รอบโอนจ่าย"],
      ["DF แพทย์เวรและค่าตรวจ OPD", "ภ.ง.ด.53 3% (นิติบุคคล) / 40(6)", "วันที่ 25 ของเดือน"],
      ["ค่าหัตถการห้องผ่าตัด OR", "หัก ณ ที่จ่ายตามประเภทรายได้", "วันที่ 25 ของเดือน"],
    ],
  )

  // 10. Long 8-Page Policy PDF: Hospital PDPA & Health Info Security Policy
  const pdpaSections = [
    {
      heading: "หมวดที่ 1 วัตถุประสงค์และขอบเขตของนโยบาย PDPA โรงพยาบาล",
      paragraphs: [
        "โรงพยาบาลสาธิต กรุ๊ป กำหนดนโยบายคุ้มครองข้อมูลส่วนบุคคลและข้อมูลสุขภาพของผู้ป่วย (PDPA & Health Information Security Policy) ให้สอดคล้องกับพระราชบัญญัติคุ้มครองข้อมูลส่วนบุคคล พ.ศ. 2562 และมาตรฐานสถานพยาบาล HA",
        "ข้อมูลสุขภาพ ประวัติการรักษา ผลตรวจทางห้องปฏิบัติการ และภาพถ่ายรังสี ถือเป็นข้อมูลส่วนบุคคลอ่อนไหว (Sensitive Personal Data ตามมาตรา 26) ต้องมีการเข้ารหัสและจำกัดสิทธิ์การเข้าถึงตามบทบาทหน้าที่",
      ],
    },
    {
      heading: "หมวดที่ 2 บทบาทหน้าที่ของเจ้าหน้าที่คุ้มครองข้อมูล (DPO) และผู้ปฏิบัติงาน",
      paragraphs: [
        "คณะกรรมการคุ้มครองข้อมูลส่วนบุคคล (DPO) ประจำโรงพยาบาลมีหน้าที่ตรวจสอบการขอเข้าถึงเวชระเบียนอิเล็กทรอนิกส์ (EMR) ทุกไตรมาส และจัดอบรมพนักงานใหม่ 100%",
        "บุคลากรทุกคนห้ามเปิดดูประวัติผู้ป่วยที่ตนเองไม่ได้รับมอบหมายให้ดูแล (Break-the-Glass ต้องระบุเหตุผลทางคลินิกและบันทึก Audit Log)",
      ],
    },
    {
      heading: "หมวดที่ 3 การขอความยินยอมและสิทธิของเจ้าของข้อมูลผู้ป่วย",
      paragraphs: [
        "การนำข้อมูลผู้ป่วยไปใช้เพื่อการรักษาพยาบาลเป็นฐานการปฏิบัติตามหน้าที่กฎหมายและสัญญา ส่วนการใช้เพื่อสื่อสารส่งเสริมสุขภาพหรือวิจัย ต้องขอความยินยอมเป็นลายลักษณ์อักษรแยกต่างหาก",
        "ผู้ป่วยมีสิทธิขอสำเนาเวชระเบียนของตนเองได้ภายใน 15 วันทำการนับแต่วันที่ยื่นคำร้องผ่านศูนย์เวชระเบียนพร้อมบัตรประชาชน",
      ],
    },
    {
      heading: "หมวดที่ 4 การควบคุมการเข้าถึงระบบ HIS และยืนยันตัวตนสองขั้นตอน",
      paragraphs: [
        "การเข้าถึงระบบฐานข้อมูลผู้ป่วยจากภายนอกหรือเครือข่ายแยกสาขาต้องผ่านระบบยืนยันตัวตนหลายปัจจัย (MFA / TOTP) และล็อกหน้าจออัตโนมัติเมื่อไม่มีการใช้งานเกิน 5 นาที",
        "รหัสผ่านระบบ HIS ต้องมีความยาวอย่างน้อย 12 ตัวอักษรและห้ามแชร์บัญชีผู้ใช้งานระหว่างเจ้าหน้าที่เวรต่อเวร",
      ],
    },
    {
      heading: "หมวดที่ 5 การส่งต่อข้อมูลระหว่างสาขาและคู่ค้าภายนอก",
      paragraphs: [
        "การส่งต่อภาพถ่ายรังสี DICOM หรือประวัติการส่งต่อผู้ป่วยไปยังสถานพยาบาลเครือข่ายต้องเข้ารหัส TLS 1.3 และทำข้อตกลงการประมวลผลข้อมูล (DPA) กับห้องปฏิบัติการภายนอกทุกแห่ง",
        "ห้ามส่งรูปถ่ายหน้าจอเวชระเบียนผู้ป่วยหรือบัตรประชาชนผ่านแอปพลิเคชันแชทสาธารณะที่ไม่ได้รับการรับรองจากฝ่ายสารสนเทศโรงพยาบาล",
      ],
    },
    {
      heading: "หมวดที่ 6 การสำรองข้อมูลและการทำลายสื่อบันทึกข้อมูล",
      paragraphs: [
        "ระบบฐานข้อมูลโรงพยาบาลทำการสำรองข้อมูลเข้ารหัสแบบอัตโนมัติทุกวัน (Daily Encrypted Backup) โดยแยกเก็บชุดสำรองไว้คนละพื้นที่ทางกายภาพ",
        "อุปกรณ์จัดเก็บข้อมูลและเอกสารกระดาษที่ครบกำหนดทำลายต้องเข้าเครื่องย่อยเอกสารแบบ Cross-Cut หรือทำลายทางกายภาพพร้อมบันทึกใบรับรองการทำลาย",
      ],
    },
    {
      heading: "หมวดที่ 7 ระยะเวลาการเก็บรักษาเวชระเบียนและภาพกล้องวงจรปิด CCTV",
      paragraphs: [
        "เวชระเบียนผู้ป่วยในและผู้ป่วยนอกตามกฎหมายสถานพยาบาล ให้เก็บรักษาอย่างน้อย 10 ปีนับจากวันที่ผู้ป่วยมารับบริการครั้งล่าสุด (และกรณีผู้เยาว์เก็บจนครบอายุ 20 ปีหรืออย่างน้อย 10 ปี)",
        "ระยะเวลาเก็บรักษาภาพกล้องวงจรปิด (CCTV) บริเวณทางเดิน ห้องยา และลานจอดรถ ให้เก็บรักษาไว้เป็นเวลา 90 วัน ก่อนระบบบันทึกซ้ำอัตโนมัติ ยกเว้นภาพที่อายัดไว้ประกอบเหตุการณ์ความเสี่ยงหรือคดีความ",
      ],
    },
    {
      heading: "หมวดที่ 8 แผนรับมือเหตุการณ์ข้อมูลรั่วไหล (Data Breach Escalation)",
      paragraphs: [
        "เมื่อพบเหตุสงสัยว่าข้อมูลส่วนบุคคลผู้ป่วยรั่วไหล ไฟล์ถูกเข้ารหัสเรียกค่าไถ่ หรือส่งเอกสารผิดผู้รับ พนักงานต้องแจ้งเจ้าหน้าที่คุ้มครองข้อมูล (DPO) และหัวหน้าฝ่ายไอทีทันทีภายใน 4 ชั่วโมง",
        "หากเหตุละเมิดมีความเสี่ยงต่อสิทธิและเสรีภาพของผู้ป่วย เจ้าหน้าที่คุ้มครองข้อมูล DPO ต้องรายงานเหตุต่อสำนักงานคณะกรรมการคุ้มครองข้อมูลส่วนบุคคล (สคส.) ภายใน 72 ชั่วโมงนับแต่ทราบเหตุ",
      ],
    },
  ]
  const doc10 = buildTextPdf(
    docPages("นโยบายคุ้มครองข้อมูลส่วนบุคคลผู้ป่วย (PDPA) และความปลอดภัยสารสนเทศ", "รหัสเอกสาร POL-PDPA-2569-10 · ฉบับ 8 หน้า", pdpaSections, true),
  )

  return [
    { filename: "01-er-triage-referral.pdf", role: "", mime: "application/pdf", buffer: doc1 },
    { filename: "02-claim-copay-guide.pdf", role: "", mime: "application/pdf", buffer: doc2 },
    { filename: "03-biomed-defibrillator-scan.pdf", role: "", mime: "application/pdf", buffer: doc3 },
    { filename: "04-pharmacy-coldchain-scan-2p.pdf", role: "", mime: "application/pdf", buffer: doc4 },
    { filename: "05-ipd-urgent-supply-form.jpg", role: "", mime: "image/jpeg", buffer: doc5 },
    { filename: "06-clinical-incident-form.png", role: "", mime: "image/png", buffer: doc6 },
    { filename: "07-ipd-room-procedure-tariff.csv", role: "", mime: "text/csv", buffer: doc7 },
    { filename: "08-hr-medical-staff-handbook.docx", role: "", mime: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", buffer: doc8 },
    { filename: "09-doctor-fee-wht-reconciliation.docx", role: "accountant", mime: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", buffer: doc9 },
    { filename: "10-hospital-pdpa-security-policy-8p.pdf", role: "", mime: "application/pdf", buffer: doc10 },
  ]
}
