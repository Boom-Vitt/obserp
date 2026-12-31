#!/usr/bin/env node
// Writes the pack's published general articles as Markdown, one file per article, for a demo-only
// Data Factory store (obserp-cli data-factory pipeline --root <dir>). Internal and confidential
// articles stay out: the Data Factory graph has no audience rule, so only the KB serves them.
//   node scripts/seed/hospital-demo/export-docs.mjs <out dir>
import { mkdirSync, readdirSync, rmSync, writeFileSync } from "node:fs"
import { join } from "node:path"
import { pathToFileURL } from "node:url"
import { codeTag, footer, readPack } from "./lib.mjs"

export function exportDocs(out) {
  if (!out) throw new Error("usage: export-docs.mjs <out dir>")
  const { org, articles } = readPack()
  const dept = new Map(org.departments.map((d) => [d.code, d.name_th]))
  mkdirSync(out, { recursive: true, mode: 0o700 })
  for (const f of readdirSync(out)) if (f.startsWith("HDG-") && f.endsWith(".md")) rmSync(join(out, f))
  const docs = articles.filter((a) => a.status === "published" && a.conf === "general")
  for (const a of docs) {
    writeFileSync(join(out, codeTag(a.code) + ".md"), [`# ${a.title}`, "",
      `- หมวด: ${a.category}`, `- หน่วยงาน: ${dept.get(a.dept)}`, `- แท็ก: ${a.tags.join(", ")}`, "",
      a.body + footer(a.code), ""].join("\n"), { mode: 0o600 })
  }
  return { out, documents: docs.length }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const out = process.argv[2]
  if (!out) { console.error("usage: export-docs.mjs <out dir>"); process.exit(2) }
  console.log(JSON.stringify(exportDocs(out)))
}
