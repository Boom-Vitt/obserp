import { readFileSync } from "node:fs";
import { resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";

const here = dirname(fileURLToPath(import.meta.url));
const uidistDir = resolve(here, "../../obserp/internal/kernel/uidist");
const html = readFileSync(resolve(uidistDir, "index.html"), "utf8");

if (/<style\b/i.test(html) || /\son\w+=/i.test(html) || /\sstyle=/i.test(html)) {
  console.error("CSP violation risk: inline style or event handler detected in uidist/index.html");
  process.exit(1);
}

const assetPaths = new Set();
const scriptRegex = /<script[^>]+src="([^"]+\.js)"/g;
const preloadRegex = /<link[^>]+rel="modulepreload"[^>]+href="([^"]+\.js)"/g;

for (const rx of [scriptRegex, preloadRegex]) {
  let match;
  while ((match = rx.exec(html)) !== null) {
    assetPaths.add(match[1].replace(/^\//, ""));
  }
}

if (assetPaths.size === 0) {
  console.error("No initial JS entry chunks found in uidist/index.html");
  process.exit(1);
}

const budgetBytes = 250 * 1024;
let totalRaw = 0;
let totalGzip = 0;

console.log("Initial entry JS payload breakdown (uidist):");
for (const relPath of [...assetPaths].sort()) {
  const buf = readFileSync(resolve(uidistDir, relPath));
  const gz = gzipSync(buf, { level: 9 }).length;
  totalRaw += buf.length;
  totalGzip += gz;
  console.log(`  - ${relPath}: raw ${(buf.length / 1024).toFixed(2)} KB | gzip ${(gz / 1024).toFixed(2)} KB`);
}

console.log(
  `TOTAL initial entry JS: raw ${(totalRaw / 1024).toFixed(2)} KB | gzip ${(totalGzip / 1024).toFixed(2)} KB (budget < 250.00 KB)`
);

if (totalGzip >= budgetBytes) {
  console.error(`Budget exceeded: ${(totalGzip / 1024).toFixed(2)} KB >= 250.00 KB`);
  process.exit(1);
}
