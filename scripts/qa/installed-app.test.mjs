import { test } from "node:test"
import assert from "node:assert/strict"
import { createHash } from "node:crypto"
import { existsSync } from "node:fs"
import { mkdtemp, writeFile, rm } from "node:fs/promises"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { installedLayout, navigationRoutes, loadReleaseRoutes, latestDesktopTag, verifyChecksum, publicLogTail, prepareLaunchProfile, waitForHealth } from "./installed-app.mjs"

test("installed layouts match both modern and published legacy CLI names", () => {
  for (const root of [join("installed"), join("installed", "squashfs-root", "usr", "bin")]) {
    assert.deepEqual(installedLayout("linux", root, true), { cli: join(root, "boombignose"), bundle: join(root, "bundle") })
    assert.deepEqual(installedLayout("linux", root, false), { cli: join(root, "obserp-cli"), bundle: join(root, "bundle") })
  }
  assert.deepEqual(installedLayout("windows", "installed", true), { cli: join("installed", "BoomBigNose-cli.exe"), bundle: join("installed", "bundle") })
  assert.deepEqual(installedLayout("windows", "installed", false), { cli: join("installed", "obserp-cli.exe"), bundle: join("installed", "bundle") })
  assert.deepEqual(installedLayout("macos", "installed", true), { cli: join("installed", "BoomBigNose.app/Contents/MacOS/BoomBigNose-cli"), bundle: join("installed", "BoomBigNose.app/Contents/Resources/bundle") })
  assert.deepEqual(installedLayout("macos", "installed", false), { cli: join("installed", "obserp.app/Contents/MacOS/obserp-cli"), bundle: join("installed", "obserp.app/Contents/Resources/bundle") })
})

test("release navigation comes only from the selected release source", () => {
  const source = 'href: "/dashboard", href: "/telesale", href: "/settings", href: "/dashboard"'
  assert.deepEqual(navigationRoutes(source), ["/dashboard", "/telesale", "/settings"])
  for (const invalid of [undefined, "", 'href: "/dashboard"', 'href: "/settings"']) assert.throws(() => navigationRoutes(invalid), /Release navigation/)
  for (const route of ["//outside.invalid", "https://outside.invalid", "/../settings", "/settings?query=value", "/settings#section", "/settings\\other"]) {
    assert.throws(() => navigationRoutes(`${source}, href: "${route}"`), /local routes/)
  }
})

test("installed smoke requires a valid route snapshot for the selected tag", async () => {
  const dir = await mkdtemp(join(tmpdir(), "qa-routes-"))
  const path = join(dir, "routes.json")
  const tag = "boombignose-v1.5.4"
  try {
    assert.throws(() => loadReleaseRoutes(path, tag), /QA_ROUTES_PATH/)
    await writeFile(path, "not json")
    assert.throws(() => loadReleaseRoutes(path, tag), /QA_ROUTES_PATH/)
    await writeFile(path, JSON.stringify({ tag, routes: ["/dashboard", "/settings"] }))
    assert.deepEqual(loadReleaseRoutes(path, tag), ["/dashboard", "/settings"])
    assert.throws(() => loadReleaseRoutes(path, "boombignose-v1.5.5"), /QA_ROUTES_PATH/)
    for (const routes of [null, [], ["/dashboard"], ["/dashboard", "/settings", "//outside.invalid"]]) {
      await writeFile(path, JSON.stringify({ tag, routes }))
      assert.throws(() => loadReleaseRoutes(path, tag), /QA_ROUTES_PATH/)
    }
  } finally { await rm(dir, { recursive: true, force: true }) }
})

test("selects the newest published desktop tag, ignoring mobile and draft releases", () => {
  assert.equal(latestDesktopTag([
    { tagName: "v9.0.0", publishedAt: "2026-11-11" },
    { tagName: "boombignose-v1.5.3", isDraft: true, publishedAt: "2026-11-12" },
    { tagName: "boombignose-v1.5.1", publishedAt: "2026-11-09" },
    { tagName: "boombignose-v1.5.2", publishedAt: "2026-11-10" },
  ]), "boombignose-v1.5.2")
  assert.throws(() => latestDesktopTag([]), /No published/)
})

test("requires one exact SHA256SUMS entry and the downloaded bytes to match", async () => {
  const dir = await mkdtemp(join(tmpdir(), "qa-checksum-"))
  try {
    const asset = join(dir, "app.tar.gz")
    await writeFile(asset, "fake release bytes")
    const hash = createHash("sha256").update("fake release bytes").digest("hex")
    await verifyChecksum(asset, `${hash}  app.tar.gz\r\n`)
    await verifyChecksum(asset, `${hash} *app.tar.gz\n`)
    await assert.rejects(verifyChecksum(asset, `${hash}  other-app.tar.gz`), /exactly one/)
    await assert.rejects(verifyChecksum(asset, `${hash}  app.tar.gz\n${hash}  app.tar.gz`), /exactly one/)
    await writeFile(asset, "tampered")
    await assert.rejects(verifyChecksum(asset, `${hash}  app.tar.gz`), /mismatch/)
  } finally { await rm(dir, { recursive: true, force: true }) }
})

test("public log tails never retain arbitrary runtime text, credentials, or SQL", () => {
  const raw = "ready secret-cookie\nError password=superprivate SELECT customer_name\nrandom-token-value\nEADDRINUSE github_pat_private"
  const tail = publicLogTail(raw)
  assert.match(tail, /readiness/)
  assert.match(tail, /port already in use/)
  for (const secret of ["secret-cookie", "superprivate", "SELECT", "customer_name", "random-token", "github_pat_private"]) assert.ok(!tail.includes(secret))
  const glibc = publicLogTail("/opt/app/postgres: /lib/x86_64-linux-gnu/libc.so.6: version `GLIBC_2.43' not found\nsecret-cookie")
  assert.match(glibc, /newer glibc/)
  assert.ok(!glibc.includes("GLIBC_2.43"))
  assert.ok(!glibc.includes("secret-cookie"))
  assert.ok(!glibc.includes("/opt/app"))
  assert.equal(publicLogTail(Array(100).fill("arbitrary secret").join("\n")).trim().split("\n").length, 80)
})

test("launch profile leaves the data directory for the app to create", async () => {
  const root = await mkdtemp(join(tmpdir(), "qa-profile-"))
  try {
    const profile = await prepareLaunchProfile(root)
    assert.equal(profile.data, join(root, "data"))
    assert.equal(profile.filesRoot, join(profile.data, "attachments"))
    assert.equal(existsSync(profile.home), true)
    assert.equal(existsSync(profile.data), false)
    assert.equal(existsSync(profile.filesRoot), false)
  } finally { await rm(root, { recursive: true, force: true }) }
})

test("a refused private data directory is classified without retaining the line", () => {
  const tail = publicLogTail("obserp: native data requires a private current-user-owned directory (0700/private ACL); refusing to change unrelated permissions password=hidden")
  assert.match(tail, /not private/)
  assert.ok(!tail.includes("password"))
  assert.ok(!tail.includes("0700"))
  assert.ok(!tail.includes("hidden"))
})

test("health accepts only the installed ERP identity, not an unrelated HTTP 200", async () => {
  await waitForHealth("http://127.0.0.1:43100", 50, async () => ({ ok: true, json: async () => ({ ok: true, app: "boombignose-erp" }) }))
  await assert.rejects(waitForHealth("http://127.0.0.1:43100", 10, async () => ({ ok: true, json: async () => ({ ok: true, app: "other" }) })), /timed out/)
  await assert.rejects(waitForHealth("http://127.0.0.1:43100", 10, async () => { throw new Error("not listening") }), /timed out/)
})
