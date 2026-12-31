import assert from "node:assert/strict"
import { randomBytes } from "node:crypto"
import { spawnSync } from "node:child_process"
import { fileURLToPath } from "node:url"
import { Encrypter, Decrypter } from "age-encryption"

const cwd = fileURLToPath(new URL("../../obserp/", import.meta.url))
const passphrase = randomBytes(24).toString("hex")
const plaintext = Buffer.from(`PGDMP public.synthetic_invoice_table ${"fake-data".repeat(10000)}`)
function go(action, data) {
  const result = spawnSync("go", ["run", "./internal/backupcrypto/testdata/interop.go"], {
    cwd, input: JSON.stringify({ Action: action, Passphrase: passphrase, Data: Buffer.from(data).toString("base64") }),
    encoding: "utf8", timeout: 120_000, maxBuffer: 2 * 1024 * 1024,
  })
  assert.equal(result.status, 0, "Go interoperability helper must succeed")
  return Buffer.from(JSON.parse(result.stdout), "base64")
}
const encrypter = new Encrypter()
encrypter.setPassphrase(passphrase)
encrypter.setScryptWorkFactor(18)
const typescriptExport = await encrypter.encrypt(plaintext)
assert.deepEqual(go("decrypt", typescriptExport), plaintext)
const goExport = go("encrypt", plaintext)
const decrypter = new Decrypter()
decrypter.addPassphrase(passphrase)
assert.deepEqual(Buffer.from(await decrypter.decrypt(goExport)), plaintext)
assert.equal(goExport.includes(Buffer.from("synthetic_invoice_table")), false)
console.log("PASS: TypeScript export -> Go restore; Go export -> TypeScript restore (synthetic data only).")
