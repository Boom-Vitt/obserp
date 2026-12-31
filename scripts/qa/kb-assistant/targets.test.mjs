import assert from "node:assert/strict"
import test from "node:test"
import { checkOrigin, footprintKB, isLoopbackPeer, linkPeers, procNetPeers } from "./targets.mjs"

test("targets refuse shared ports and non-loopback hosts", () => {
  assert.equal(checkOrigin("https://127.0.0.1:3199/x"), "https://127.0.0.1:3199")
  for (const o of ["http://127.0.0.1:3100", "http://127.0.0.1:3200", "http://10.0.0.2:3199"]) assert.throws(() => checkOrigin(o))
})

test("egress peers: loopback is allowed, anything else is reported", () => {
  assert.ok(isLoopbackPeer("127.0.0.1:11434") && isLoopbackPeer("[::1]:8080"))
  assert.ok(!isLoopbackPeer("100.64.1.2:3443") && !isLoopbackPeer("[2606:4700::1]:443"))
  const proc = [
    "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
    "   0: 0100007F:A1B2 0100007F:2CAA 01 00000000:00000000 00:00000000 00000000 10123 0 1",
    "   1: 0F02000A:A1B3 22D8B85D:01BB 01 00000000:00000000 00:00000000 00000000 10123 0 2",
    "   2: 0F02000A:A1B4 22D8B85D:01BB 01 00000000:00000000 00:00000000 00000000 10999 0 3",
    "   3: 0100007F:A1B5 0100007F:2CAA 0A 00000000:00000000 00:00000000 00000000 10123 0 4",
    "   4: 00000000000000000000000001000000:A1B6 0000000000000000FFFF00000100007F:1F90 01 0:0 0:0 0 10123 0 5",
  ].join("\n")
  assert.deepEqual(procNetPeers(proc, "10123"), ["127.0.0.1:11434", "93.184.216.34:443", "127.0.0.1:8080"])
  // A phone's link to the Mac's Tailscale relay port is reported in readable form.
  const relay = "   0: 0F02000A:A1B7 6F646B64:2CAA 01 00000000:00000000 00:00000000 00000000 10123 0 6"
  assert.deepEqual(procNetPeers(relay, "10123"), ["100.107.100.111:11434"])
})

test("a linked phone may reach only the org server's own address and port", async () => {
  assert.deepEqual([...await linkPeers("https://127.0.0.1:3445")], ["127.0.0.1:3445"])
  assert.deepEqual([...await linkPeers("https://127.0.0.1")], ["127.0.0.1:443"])
  assert.equal((await linkPeers(undefined)).size, 0)
})

test("memory is the summed phys_footprint of each process, not the summary line twice", () => {
  const out = [
    "python3.12 [24905]: 64-bit    Footprint: 17315508728 B (16384 bytes per page)",
    "obserpd [24721]: 64-bit    Footprint: 152699768 B (16384 bytes per page)",
    "Summary Footprint: 17468208496 B",
  ].join("\n")
  assert.equal(Math.round(footprintKB(out) / 1024), 16659)
})
