import assert from "node:assert/strict"
import { existsSync, readFileSync } from "node:fs"
import { dirname, join, normalize, sep } from "node:path"
import test from "node:test"
import { fileURLToPath } from "node:url"

const root = fileURLToPath(new URL("../..", import.meta.url))

const files = [
  "README.md",
  "README.en.md",
  "README.th.md",
  "CONTRIBUTING.md",
  "CODE_OF_CONDUCT.md",
  ".github/SECURITY.md",
  "docs/compliance/README.md",
  "docs/compliance/ROADMAP.md",
  "docs/local-ai-models.md",
  "docs/architecture/0001-server-stack-and-rollout.md",
]

test("relative links in the product docs resolve", () => {
  const missing = []
  for (const file of files) {
    const text = readFileSync(join(root, file), "utf8")
    const re = /!\[[^\]]*\]\(([^)\s]+)\)|\[[^\]]+\]\(([^)\s]+)\)/g
    let match
    while ((match = re.exec(text))) {
      const raw = match[1] ?? match[2]
      if (/^(https?:|mailto:|#)/.test(raw)) continue
      const pathOnly = decodeURIComponent(raw.split("#")[0].split("?")[0])
      if (!pathOnly) continue
      const target = normalize(join(root, dirname(file), pathOnly))
      const rootPrefix = root.endsWith(sep) ? root : root + sep
      if (target !== root && !target.startsWith(rootPrefix)) {
        missing.push(`${file} -> ${raw}`)
        continue
      }
      if (!existsSync(target)) missing.push(`${file} -> ${raw}`)
    }
  }
  assert.deepEqual(missing, [])
})
