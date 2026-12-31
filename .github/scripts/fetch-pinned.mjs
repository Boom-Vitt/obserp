// Downloads a pinned upstream server release for this host, checks both digests and unpacks it:
//   node .github/scripts/fetch-pinned.mjs auth|postgrest DIRECTORY
// Both are official upstream releases the PR CI Supabase stack pins: Auth v2.197.0, PostgREST v16.5.
import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { createHash } from "node:crypto"
import { mkdirSync, readFileSync, writeFileSync } from "node:fs"
import { join, resolve } from "node:path"
import { pathToFileURL } from "node:url"

const auth = "https://github.com/supabase/auth/releases/download/v2.197.0/auth-v2.197.0-"
const postgrest = "https://github.com/PostgREST/postgrest/releases/download/v16.5/postgrest-v16.5-"
export const pins = {
  auth: {
    "darwin-arm64": { url: `${auth}darwin-arm64.tar.gz`, archiveSha256: "3fb7998e7061e2c14f3f9555b1d94d447358c965395728e0d81eac82e0e5868b", binarySha256: "54a5afe7997bd16ab5244ab12c02905048b270a8f76eebf95739a6d364ffe01f" },
    "linux-x64": { url: `${auth}amd64.tar.xz`, archiveSha256: "b5c2991d1df760c9b099c1c2395a94bd1c2f83ed58901934921997179dc9f7ea", binarySha256: "c66b5efc816ccf3e13c24022bdefd5c6a9bea1fd1a1aeb9c586e1279c75a6306" },
  },
  postgrest: {
    "darwin-arm64": { url: `${postgrest}macos-aarch64.tar.xz`, archiveSha256: "d8095cb439de0a3151036df542139e7afca5cebb109ce7f1bae52b3a97e9846a", binarySha256: "5658eb9d0b17f0c6733b13f644a7e36024617177b2503aeeb37b40bb129eb174" },
    "linux-x64": { url: `${postgrest}linux-static-x86-64.tar.xz`, archiveSha256: "5099e7ada38f9f6846cd87c14c5f158b7c165f1e9959665ad412e61f4dceba95", binarySha256: "cc218dc89e882ae2b828b3e8d08a1cffd29f4fa126a0869b038ac9e3a12c357d" },
  },
}

const sha256 = bytes => createHash("sha256").update(bytes).digest("hex")

export async function fetchPinned(name, directory, host = `${process.platform}-${process.arch}`, download = fetch) {
  const pin = pins[name]?.[host]
  assert(pin, `No pinned ${name} release for ${host}`)
  let bytes
  // GitHub release downloads to the self-hosted runners stall now and then; the sha256 pin makes a retry safe.
  for (let attempt = 1; !bytes; attempt++) {
    try {
      const response = await download(pin.url, { signal: AbortSignal.timeout(120_000) })
      assert(response.ok, `Pinned ${name} download failed`)
      bytes = Buffer.from(await response.arrayBuffer())
    } catch (error) {
      if (attempt === 3) throw error
      await new Promise(done => setTimeout(done, attempt * 5_000))
    }
  }
  assert.equal(sha256(bytes), pin.archiveSha256, `${name} archive pin differs`)
  mkdirSync(directory, { recursive: true, mode: 0o700 })
  const archive = join(directory, "release.tar")
  writeFileSync(archive, bytes, { mode: 0o600 })
  execFileSync("tar", ["-xf", archive, "-C", directory])
  const binary = join(directory, name)
  assert.equal(sha256(readFileSync(binary)), pin.binarySha256, `${name} binary pin differs`)
  return binary
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const [name, directory] = process.argv.slice(2)
  console.log(await fetchPinned(name, resolve(directory ?? "")))
}
