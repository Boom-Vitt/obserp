import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { createHash } from "node:crypto"
import { existsSync, mkdtempSync, mkdirSync, readFileSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import test from "node:test"
import { fetchPinned, pins } from "./fetch-pinned.mjs"

const sha256 = (bytes) => createHash("sha256").update(bytes).digest("hex")
const binary = "#!/bin/sh\necho fixture\n"

// A release archive with one `fixture` binary, pinned for a host no runner has.
function release(t) {
  const root = mkdtempSync(join(tmpdir(), "fetch-pinned-"))
  mkdirSync(join(root, "src"))
  writeFileSync(join(root, "src", "fixture"), binary)
  execFileSync("tar", ["-czf", join(root, "release.tgz"), "-C", join(root, "src"), "fixture"])
  const archive = readFileSync(join(root, "release.tgz"))
  pins.fixture = { "test-host": { url: "https://example.invalid/fixture.tgz", archiveSha256: sha256(archive), binarySha256: sha256(binary) } }
  t.after(() => { delete pins.fixture })
  return { root, archive }
}

test("a pinned release is downloaded, both digests are checked, and its binary returned", async (t) => {
  const { root, archive } = release(t)
  const urls = []
  const path = await fetchPinned("fixture", join(root, "out"), "test-host", async (url) => { urls.push(url); return new Response(archive) })
  assert.deepEqual(urls, ["https://example.invalid/fixture.tgz"])
  assert.equal(path, join(root, "out", "fixture"))
  assert.equal(readFileSync(path, "utf8"), binary)
})

test("an archive or a binary that differs from its pin is refused", async (t) => {
  const { root, archive } = release(t)
  const tampered = async () => new Response(Buffer.concat([archive, Buffer.from("x")]))
  await assert.rejects(fetchPinned("fixture", join(root, "a"), "test-host", tampered), /fixture archive pin differs/)
  assert.equal(existsSync(join(root, "a")), false, "nothing is unpacked from an archive that fails its pin")
  const original = async () => new Response(archive)
  await assert.rejects(fetchPinned("fixture", join(root, "c"), "other-host", original), /No pinned fixture release for other-host/)
  pins.fixture["test-host"].binarySha256 = "0".repeat(64)
  await assert.rejects(fetchPinned("fixture", join(root, "b"), "test-host", original), /fixture binary pin differs/)
})

test("Auth and PostgREST are pinned to their official releases for both CI hosts", () => {
  for (const [name, repository] of [["auth", "supabase/auth"], ["postgrest", "PostgREST/postgrest"]]) {
    for (const host of ["darwin-arm64", "linux-x64"]) {
      const pin = pins[name][host]
      assert.ok(pin.url.startsWith(`https://github.com/${repository}/releases/download/`), `${name} ${host}`)
      assert.match(pin.archiveSha256, /^[0-9a-f]{64}$/)
      assert.match(pin.binarySha256, /^[0-9a-f]{64}$/)
    }
  }
})
