import assert from "node:assert/strict"
import { spawnSync } from "node:child_process"
import { chmodSync, mkdtempSync, mkdirSync, readFileSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import test from "node:test"
import { fileURLToPath } from "node:url"

const script = fileURLToPath(new URL("./apt-install.sh", import.meta.url))

function run(packages, failUpdates) {
  const root = mkdtempSync(join(tmpdir(), "apt-install-"))
  const bin = join(root, "bin")
  const log = join(root, "sudo.log")
  const dns = join(root, "dns.txt")
  mkdirSync(bin)
  writeFileSync(join(bin, "sudo"), `#!/bin/sh
printf '%s\\n' "$*" >> ${JSON.stringify(log)}
if [ "$1" = tee ]; then
  if [ "$2" = /etc/resolv.conf ]; then cat > ${JSON.stringify(dns)}; else cat >/dev/null; fi
  exit 0
fi
case "$*" in
  *"apt-get update"*)
    count=$(grep -c "apt-get update" ${JSON.stringify(log)} || true)
    [ "$count" -gt ${failUpdates} ]
    ;;
  *"apt-get install"*) exit 0 ;;
  *) exit 1 ;;
esac
`)
  writeFileSync(join(bin, "sleep"), "#!/bin/sh\nexit 0\n")
  chmodSync(join(bin, "sudo"), 0o755)
  chmodSync(join(bin, "sleep"), 0o755)
  const result = spawnSync("sh", [script, ...packages], {
    env: { ...process.env, PATH: `${bin}:${process.env.PATH}` },
    encoding: "utf8",
  })
  return {
    status: result.status,
    stderr: result.stderr,
    log: readFileSync(log, "utf8"),
    dns: safeRead(dns),
  }
}

function safeRead(path) {
  try { return readFileSync(path, "utf8") } catch { return "" }
}

test("apt-install requires at least one package", () => {
  const result = spawnSync("sh", [script], { encoding: "utf8" })
  assert.equal(result.status, 2)
})

test("a successful first attempt does not replace resolver DNS", () => {
  const result = run(["postgresql", "postgresql-client"], 0)
  assert.equal(result.status, 0)
  assert.match(result.log, /80-retries/)
  assert.match(result.log, /apt-get install -y postgresql postgresql-client/)
  assert.equal(result.dns, "")
})

test("later attempts fall back to 1.1.1.1 and 8.8.8.8", () => {
  const result = run(["postgresql"], 1)
  assert.equal(result.status, 0)
  assert.match(result.dns, /nameserver 1\.1\.1\.1\nnameserver 8\.8\.8\.8\n/)
  assert.equal(result.log.split("apt-get update").length - 1, 2)
})

test("three failed updates exit 1", () => {
  const result = run(["postgresql"], 9)
  assert.equal(result.status, 1)
  assert.match(result.dns, /nameserver 8\.8\.8\.8/)
})
