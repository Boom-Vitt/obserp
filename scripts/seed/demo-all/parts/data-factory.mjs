// Assistant conversations for /data-factory: staff questions answered from the hospital pack's published general
// articles, imported through the page's own import (a Claude.ai-style conversations.json) by the workspace admin.
// General articles only, like the demo store's documents: the Data Factory has no audience rule. Never the page's
// "collect" action: that reads the AI sessions of whoever runs the daemon. Each conversation keeps a stable id, so a
// re-import rewrites the same session files and adds nothing. Needs the daemon at --origin (skip it with --skip).
import { mkdtempSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { setTimeout as delay } from "node:timers/promises"
import { dirname, join } from "node:path"
import { exportDocs } from "../../hospital-demo/export-docs.mjs"
import { readPack } from "../../hospital-demo/lib.mjs"
import { buildHospitalDemoDocs } from "../hospital-knowledge-docs.mjs"

export const after = ["org"]

// Staff ask with context, as they do in the app. The Data Factory counts a question under 60 characters as a short
// steer, not a training pair (internal/datafactory/export.go Kind). One speaker per conversation, so the polite
// particles (ค่ะ/คะ or ครับ) stay the same throughout it.
const PERSONAS = [
  ["สวัสดีค่ะ ดิฉันเป็นพยาบาลประจำหอผู้ป่วยใน สาขา 1 อยากสอบถามว่า", "ขอถามต่ออีกเรื่องนะคะ ", " รบกวนช่วยอธิบายหน่อยนะคะ ขอบคุณค่ะ"],
  ["รบกวนสอบถามครับ ผมเพิ่งย้ายมาประจำฝ่ายเภสัชกรรม สาขา 2 ", "แล้วอีกเรื่องหนึ่งครับ ", " ช่วยตอบหน่อยครับ ขอบคุณครับ"],
  ["ขอสอบถามระเบียบของโรงพยาบาลหน่อยค่ะ ตอนนี้ทำงานที่แผนกผู้ป่วยนอก ", "ถามเพิ่มอีกข้อค่ะ ", " ขอบคุณล่วงหน้าค่ะ"],
  ["สวัสดีครับ ผมเป็นเจ้าหน้าที่ธุรการ สำนักงานกลาง มีคำถามว่า", "ขอถามต่ออีกข้อครับ ", " รบกวนด้วยครับ"],
  ["ช่วยตอบหน่อยค่ะ หัวหน้าเวรให้มาถามผู้ช่วยในระบบว่า", "อีกเรื่องหนึ่งค่ะ ", " ขอรายละเอียดด้วยนะคะ"],
  ["ขอคำแนะนำครับ ผมเป็นพนักงานใหม่ฝ่ายซ่อมบำรุง สาขา 3 ", "แล้วอีกข้อครับ ", " ขอบคุณครับ"],
]
export function ask(question, n, k) {
  const [open, follow, close] = PERSONAS[n % PERSONAS.length]
  const text = (k ? follow : open) + question.trim() + close
  return [...text].length >= 60 ? text : text + (close.includes("ครับ") ? " ช่วยอธิบายให้ละเอียดหน่อยครับ" : " ช่วยอธิบายให้ละเอียดหน่อยนะคะ")
}

export function conversations(articles, id) {
  const general = articles.filter((a) => a.status === "published" && a.conf === "general")
  const byFile = Map.groupBy(general, (a) => a.file)
  const out = []
  for (const list of byFile.values()) {
    for (let i = 0; i + 1 < list.length; i += 2) {
      const n = out.length
      const day = new Date(Date.UTC(2026, 9, 1 + n, 2 + (n % 6), (n * 7) % 60))
      const at = (minutes) => new Date(day.getTime() + minutes * 60e3).toISOString()
      const turns = [list[i], list[i + 1]].flatMap((a, k) => [
        { sender: "human", text: ask(a.q, n, k), at: at(k * 4) },
        { sender: "assistant", text: `${a.body}\n\nอ้างอิง: ${a.code} ${a.title}`, at: at(k * 4 + 1) },
      ])
      out.push({
        uuid: id("conversation", list[i].code),
        name: list[i].title,
        created_at: turns[0].at,
        chat_messages: turns.map((t, k) => ({ uuid: id("message", list[i].code, k), sender: t.sender, text: t.text, created_at: t.at })),
      })
    }
  }
  return out
}

export async function seed(ctx) {
  const list = conversations(readPack().articles, (...p) => ctx.id("data-factory", ...p))
  const dir = mkdtempSync(join(tmpdir(), "demo-all-df-"))
  try {
    const file = join(dir, "conversations.json")
    writeFileSync(file, JSON.stringify(list), { mode: 0o600 })
    const res = await ctx.api("POST", "/api/v2/ai/data-factory/import", { path: file })

    const current = await ctx.api("GET", "/api/v2/ai/knowledge")
    const existing = new Map((current?.status?.files || []).map((f) => [f.name, f]))
    const docs = await buildHospitalDemoDocs()
    let uploaded = 0
    for (const doc of docs) {
      if (existing.has(doc.filename)) continue
      const form = new FormData()
      if (doc.role) form.append("role", doc.role)
      form.append("file", new Blob([doc.buffer], { type: doc.mime }), doc.filename)
      await ctx.api("POST", "/api/v2/ai/knowledge", form)
      uploaded++
    }
    const retryNeeded = docs.some((d) => existing.get(d.filename)?.state === "failed")
    if (uploaded === 0 && retryNeeded) {
      await ctx.api("POST", "/api/v2/ai/knowledge")
    }
    let st = (await ctx.api("GET", "/api/v2/ai/knowledge"))?.status
    const deadline = Date.now() + 180_000
    while (st?.state === "learning" && Date.now() < deadline) {
      await delay(1000)
      st = (await ctx.api("GET", "/api/v2/ai/knowledge"))?.status
    }
    const ready = (st?.files || []).filter((f) => f.state === "ready" || !f.state).length
    const flagged = (st?.files || []).filter((f) => f.state === "flagged").length
    const docsDir = join(dirname(ctx.dataDir), "data-factory-docs")
    const exported = exportDocs(docsDir)
    const confirmed = await ctx.api("POST", "/api/v2/ai/data-factory/pipeline/roots", {
      roots: [docsDir],
      confirm: true,
    })
    const ov = res.overview
    return {
      conversations: list.length,
      imported: res.import.imported,
      sessions: ov.sessions,
      messages: ov.messages,
      pairs: ov.pairs,
      knowledge_uploaded: uploaded,
      knowledge_total: st?.documents ?? 0,
      knowledge_ready: ready,
      knowledge_flagged: flagged,
      docs_dir: docsDir,
      docs_exported: exported.documents,
      confirmed_roots: confirmed.confirmed_roots,
    }
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
}
