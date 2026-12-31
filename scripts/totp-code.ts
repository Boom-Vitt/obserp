import { createHmac } from "node:crypto"

/** Six-digit TOTP (SHA-1, 30s) for a base32 secret. Used by the unseeded signup flow. */
export function totpCode(secretBase32: string, at = Date.now()): string {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
  let bits = ""
  for (const char of secretBase32.replace(/=+$/g, "").toUpperCase().replace(/[^A-Z2-7]/g, "")) {
    const value = alphabet.indexOf(char)
    if (value < 0) continue
    bits += value.toString(2).padStart(5, "0")
  }
  const key = Uint8Array.from(bits.match(/.{8}/g)?.map((part) => Number.parseInt(part, 2)) ?? [])
  const counter = Math.floor(at / 30_000)
  const message = Buffer.alloc(8)
  message.writeBigUInt64BE(BigInt(counter))
  const digest = createHmac("sha1", key).update(message).digest()
  const offset = digest[digest.length - 1]! & 0xf
  return String((digest.readUInt32BE(offset) & 0x7fffffff) % 1_000_000).padStart(6, "0")
}
