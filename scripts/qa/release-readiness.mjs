// Pre-release verification matrix (#778). Every owner check that needs a physical
// device, an external service or the installed app is mapped to the checked-in
// source and the automated tests that cover its software side. `--check` fails
// when any mapped file, the release signer or an installer script is missing, so
// a release commit cannot drift from the checklist the owner works through.
// Passing does not replace the owner's device checks; see docs/qa/RELEASE-VERIFICATION.md.
import { createHash } from 'node:crypto';
import { readFileSync, statSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

export const SIGNERS_PATH = '.github/release-allowed-signers';
export const SIGNER_PRINCIPAL = 'obserp-release';
export const INSTALLER_PATHS = ['packaging/windows/obserp.nsi', 'packaging/macos/make-dmg.sh'];
export const DOC_PATH = 'docs/qa/RELEASE-VERIFICATION.md';

export const CATEGORIES = [
  ['desktop-macos', 'Desktop (macOS)'],
  ['mobile', 'Mobile (physical phone)'],
  ['notifications', 'Notifications and delivery'],
  ['thai-tax-payroll-banking', 'Thai tax, payroll and banking'],
  ['identity', 'Identity'],
  ['windows-linux', 'Windows and Linux'],
];

export const PREREQUISITES = [
  {
    issue: 752, resolvedBy: 806, title: 'Desktop mail, APNs and loopback cron scheduler',
    sources: ['obserp/internal/bundle/cron.go', 'obserp/internal/bundle/delivery.go', 'obserp/internal/bundle/bundle.go',
      'obserp/internal/bundle/runtime_config.go', 'obserp/internal/kernel/ws_bus.go', 'docs/obserp/BUNDLE.md'],
    tests: ['obserp/internal/bundle/cron_test.go', 'obserp/internal/kernel/ws_bus_test.go'],
  },
  {
    issue: 470, resolvedBy: 801, title: 'Release signing key and interim Windows SmartScreen policy',
    sources: [SIGNERS_PATH, '.github/scripts/release-signature.sh', '.github/scripts/release-trust.mjs', '.github/scripts/release-policy.py',
      'packaging/windows/verify-signature.ps1', 'packaging/macos/sign.sh', 'docs/obserp/RELEASE.md', 'docs/obserp/WINDOWS-SIGNING.md'],
    tests: ['.github/scripts/publish-installers.test.mjs', '.github/scripts/release-trust.test.mjs', '.github/scripts/macos-signing.test.mjs',
      '.github/scripts/test_release_policy.py', 'packaging/windows/verify-signature.test.ps1'],
  },
  {
    issue: 753, resolvedBy: 806, title: 'OBSERP_UPDATE_FEED_URL feed and private-repo manual upgrade',
    sources: ['obserp/internal/update/feed.go', 'obserp/internal/update/plan.go', 'obserp/internal/update/apply_common.go',
      'obserp/internal/bundle/slim.go', 'docs/obserp/UPDATE.md'],
    tests: ['obserp/internal/update/feed_test.go', 'obserp/internal/update/plan_test.go', 'obserp/internal/update/apply_test.go',
      'obserp/internal/bundle/slim_test.go'],
  },
];

export const ITEMS = [
  // Desktop (macOS)
  {
    issue: 668, category: 'desktop-macos', title: 'Rounded macOS icon after updating the installed app',
    owner: 'Finder and Dock show the rounded tile after a normal update and reopen.',
    sources: ['packaging/macos/icon.icns', 'packaging/brand/render.py', 'packaging/macos/make-dmg.sh'],
    tests: ['packaging/brand/test_render.py'],
  },
  {
    issue: 700, category: 'desktop-macos', title: 'Upgrade interaction from an older installed build',
    owner: 'Disposable older profile upgrades; edits, operator access and first signup behave.',
    sources: ['obserp/internal/erpcore/auth.go', 'obserp/internal/nativeauth/service.go', 'obserp/internal/bundle/config.go'],
    tests: ['obserp/internal/erpcore/sso_session_test.go', 'obserp/internal/bundle/upgrade_integration_test.go',
      'obserp/internal/bundle/config_test.go'],
  },
  {
    issue: 703, category: 'desktop-macos', title: 'Native fullscreen, zoom and resizing',
    owner: 'Green button, Escape, Ctrl+Cmd+F, Option-zoom and edge resizing on a real window.',
    sources: ['obserp/cmd/obserp/main.go', 'obserp/internal/shell/confirm.go', 'obserp/internal/shell/screens.go',
      'docs/qa/desktop-window.md'],
    tests: ['obserp/cmd/obserp/main_test.go', 'obserp/internal/shell/window_options_test.go',
      'obserp/internal/shell/confirm_test.go'],
  },
  {
    issue: 586, category: 'desktop-macos', title: 'Local drive over the private link from a second device and the mobile app',
    owner: 'Tailnet upload/download over 10 MB, Office previews, delete-forever and refusal off the tailnet.',
    sources: ['obserp/internal/modules/workspace/handler.go', 'obserp/internal/bundle/tailnet.go', 'docs/drive.md'],
    tests: ['obserp/internal/modules/workspace/handler_test.go', 'obserp/internal/bundle/tailnet_test.go'],
  },
  {
    issue: 619, category: 'desktop-macos', title: 'AI tool-call log with the live local model',
    owner: 'A live local-model ERP question writes a redacted row on /audit/agent-tools; members are refused.',
    sources: ['obserp/internal/agent/camel.go', 'ui/src/routes/workspace/index.tsx', 'db/migrations/20261116150000_agent_tool_audit.sql'],
    tests: ['obserp/internal/agent/agent_test.go', 'db/tests/agent_tool_audit.sql'],
  },
  {
    issue: 751, category: 'desktop-macos', title: 'Offline passkeys in the system browser',
    owner: 'Offline sign-in passkey and second-step passkey in Safari/Chrome and the paired phone browser.',
    sources: ['obserp/internal/nativeauth/webauthn.go', 'obserp/cmd/obserpd/auth_handlers.go', 'ui/src/routes/ops/index.tsx'],
    tests: ['obserp/internal/nativeauth/nativeauth_test.go', 'obserp/internal/bundle/passkeys_test.go',
      'obserp/cmd/obserpd/server_test.go'],
  },
  {
    issue: 698, category: 'desktop-macos', title: 'Typing and saving in the upgraded installed app',
    owner: 'Upgraded installed app: type right after a page opens (sign-in included) and save; text is kept, no field freezes.',
    sources: ['ui/src/routes/commercial/index.tsx', 'ui/src/routes/finance/index.tsx', 'obserp/internal/kernel/static_embed.go'],
    tests: ['ui/src/__tests__/spa.test.ts', 'obserp/internal/kernel/static_embed_test.go'],
  },
  // Mobile (physical phone)
  {
    issue: 624, category: 'mobile', title: 'Mobile approvals inbox',
    owner: 'Approve/reject each approval kind with comments and reasons on a real phone.',
    sources: ['ui/src/routes/ops/index.tsx', 'obserp/internal/modules/ops/handler.go', 'mobile/ios/Runner/SceneDelegate.swift'],
    tests: ['obserp/cmd/obserpd/mobile_runtime_test.go', 'db/tests/approval_decisions.sql'],
  },
  {
    issue: 646, category: 'mobile', title: 'Paired phone desktop-agent chat',
    owner: 'Agent picker, isolated transcripts and recovery on a paired physical phone.',
    sources: ['ui/src/components/ai/AiChat.tsx', 'obserp/cmd/obserpd/ai_handlers.go', 'obserp/internal/agent/subagent.go'],
    tests: ['obserp/cmd/obserpd/ai_handlers_test.go', 'obserp/internal/agent/agent_test.go'],
  },
  {
    issue: 656, category: 'mobile', title: 'Offline expense capture',
    owner: 'Airplane-mode receipt capture survives relaunch and syncs exactly once per account.',
    sources: ['ui/src/routes/finance/index.tsx', 'obserp/internal/syncmesh/intent.go', 'docs/mobile/offline-expenses.md'],
    tests: ['obserp/internal/syncmesh/syncmesh_test.go', 'obserp/cmd/obserpd/mobile_runtime_test.go'],
  },
  {
    issue: 602, category: 'mobile', title: 'Physical inventory scanners (USB scanner and phone camera)',
    owner: 'USB keyboard scanner and phone camera count, receive and pick exactly one unit per scan.',
    sources: ['ui/src/routes/ops/index.tsx', 'obserp/internal/modules/ops/handler.go'],
    tests: ['obserp/internal/modules/ops/handler_test.go'],
  },
  {
    issue: 688, category: 'mobile', title: 'Google sign-in and authenticators on real devices',
    owner: 'Real Google OAuth client, system-browser sign-in, TOTP and recovery codes on desktop and phone.',
    sources: ['obserp/internal/nativeauth/totp.go', 'obserp/internal/nativeauth/oidc.go', 'mobile/ios/Runner/AppDelegate.swift'],
    tests: ['obserp/internal/bundle/otp_ratelimit_test.go', 'mobile/ios/RunnerTests/RunnerTests.swift'],
  },
  // Notifications and delivery (needs #752)
  {
    issue: 562, category: 'notifications', blockedBy: [752], title: 'Team chat notifications on physical devices',
    owner: 'Generic APNs alert for a locked phone; mute, unmute and removal behave.',
    sources: ['obserp/internal/kernel/ws_bus.go', 'mobile/ios/Runner/MobilePushState.swift'],
    tests: ['obserp/internal/kernel/ws_bus_test.go', 'mobile/ios/RunnerTests/RunnerTests.swift', 'db/tests/team_chat.sql'],
  },
  {
    issue: 613, category: 'notifications', blockedBy: [752], title: 'Clinic reminder and practitioner push receipt',
    owner: 'One Thai/English reminder per booking through the real sender; practitioner push on a device.',
    sources: ['obserp/internal/bundle/delivery.go', 'obserp/internal/modules/commercial/handler.go'],
    tests: ['db/tests/clinic_appointments.sql', 'obserp/internal/modules/commercial/handler_test.go'],
  },
  {
    issue: 626, category: 'notifications', blockedBy: [752], title: 'Sign-in alert delivery on physical devices',
    owner: 'Bilingual sign-in email arrives once per sign-in; revoked sessions are refused.',
    sources: ['obserp/internal/bundle/security_events.go', 'obserp/internal/kernel/cookie_vault.go'],
    tests: ['obserp/internal/bundle/security_events_test.go', 'obserp/internal/kernel/kernel_test.go'],
  },
  {
    issue: 627, category: 'notifications', blockedBy: [752], title: 'iOS push provider and physical-device delivery',
    owner: 'Private APNs provider delivers generic approval, agent and OCR alerts to an enrolled iPhone.',
    sources: ['obserp/internal/bundle/delivery.go', 'mobile/ios/Runner/MobilePushState.swift', 'docs/mobile/push-notifications.md'],
    tests: ['obserp/internal/bundle/cron_test.go', 'mobile/ios/RunnerTests/RunnerTests.swift'],
  },
  {
    issue: 636, category: 'notifications', blockedBy: [752], title: 'Notification email delivery and channel preferences',
    owner: 'Real mailbox receives one fixed-label email; preference changes discard queued mail.',
    sources: ['obserp/internal/bundle/cron.go', 'docs/notifications.md'],
    tests: ['db/tests/notification_center.sql', 'db/tests/notification_completion.sql'],
  },
  {
    issue: 597, category: 'notifications', blockedBy: [752], title: 'Customer reminder delivery and scheduler configuration',
    owner: 'One reminder per invoice stage through the real sender; preference link opt-out works.',
    sources: ['obserp/internal/bundle/cron.go', 'obserp/internal/modules/finance/handler.go', 'docs/customer-statements.md'],
    tests: ['obserp/internal/bundle/cron_test.go', 'obserp/internal/modules/finance/handler_test.go'],
  },
  {
    issue: 557, category: 'notifications', blockedBy: [752], title: 'Inbox retention scheduling and connected-channel acceptance',
    owner: 'Approved retention periods purge synthetic messages on a test install; SLA cron runs.',
    sources: ['obserp/internal/modules/commercial/handler.go',
      'db/migrations/20261120040036_inbox_retention_command_locks.sql'],
    tests: ['db/tests/inbox_admin_completion.sql', 'db/tests/inbox_sla_history.sql'],
  },
  {
    issue: 553, category: 'notifications', blockedBy: [752], title: 'POS PromptPay recipient and receipt delivery',
    owner: 'Bank app shows the registered PromptPay recipient; an emailed POS receipt opens without login.',
    sources: ['obserp/internal/modules/commercial/handler.go', 'ui/src/routes/commercial/index.tsx'],
    tests: ['db/tests/pos_checkout.sql', 'db/tests/pos_completion.sql'],
  },
  // Thai tax, payroll and banking (external programs)
  {
    issue: 547, category: 'thai-tax-payroll-banking', title: 'PND.3 / PND.53 export trial import into RD Prep',
    owner: 'Synthetic PND.3 and PND.53 files import into RD Prep without errors.',
    sources: ['obserp/internal/modules/finance/handler.go', 'ui/src/routes/finance/index.tsx'],
    tests: ['db/tests/vat_wht.sql', 'db/tests/vat_wht_fixes.sql', 'obserp/internal/modules/finance/handler_test.go'],
  },
  {
    issue: 606, category: 'thai-tax-payroll-banking', title: 'PND.1 / PND.1 Kor filing files and the 50 bis print',
    owner: 'PND.1, PND.1 Kor and fund files load in the RD program; an accountant reviews the 50 bis print.',
    sources: ['obserp/internal/modules/ops/handler.go', 'docs/finance/salary-withholding.md'],
    tests: ['db/tests/payroll.sql', 'obserp/internal/modules/ops/handler_test.go'],
  },
  {
    issue: 603, category: 'thai-tax-payroll-banking', title: 'Printed vendor withholding certificates',
    owner: 'An accountant reviews the nine printed A4 synthetic certificate pages.',
    sources: ['obserp/internal/modules/finance/handler.go', 'docs/finance/vendor-payment-runs.md'],
    tests: ['db/tests/vendor_payment_certificates.sql', 'db/tests/vendor_payment_run.sql', 'db/tests/wht_payee_metadata.sql'],
  },
  {
    issue: 554, category: 'thai-tax-payroll-banking', title: 'SSO importer and SSF spreadsheet imports',
    owner: 'SSO 1-10 text file passes the SSO validation program; SSF spreadsheets import.',
    sources: ['obserp/internal/modules/ops/handler.go', 'ui/src/routes/ops/index.tsx'],
    tests: ['db/tests/hr_expense_reporting_line.sql', 'obserp/internal/modules/ops/handler_test.go'],
  },
  {
    issue: 617, category: 'thai-tax-payroll-banking', title: 'Payment-slip authenticity against a bank sandbox',
    owner: 'Bank sandbox confirms or rejects synthetic slips; the ERP never auto-posts settlement.',
    sources: ['obserp/internal/modules/finance/handler.go', 'obserp/internal/ocrreview/vault.go'],
    tests: ['db/tests/payment_slips.sql', 'obserp/internal/ocrreview/vault_test.go'],
  },
  // Identity
  {
    issue: 663, category: 'identity', title: 'OIDC with the deployment identity provider',
    owner: 'Real IdP JIT sign-in, MFA step-up and owner recovery on a disposable Pro web deployment.',
    sources: ['obserp/internal/nativeauth/oidc.go', 'db/migrations/20261117040000_workspace_oidc.sql', 'docs/OIDC_SSO.md'],
    tests: ['obserp/internal/erpcore/sso_session_test.go', 'db/tests/workspace_oidc.sql', 'scripts/test-oidc-sso.mjs'],
  },
  // Windows and Linux (needs #470 for a trusted signed build)
  {
    issue: 694, category: 'windows-linux', blockedBy: [470], title: 'Windows installer install failure and installed-release QA',
    owner: 'The next Windows setup installs and reports /api/health on a real PC.',
    sources: ['packaging/windows/obserp.nsi', 'packaging/windows/hoist-pnpm.mjs', 'obserp/internal/bundle/postgres.go',
      'docs/obserp/WINDOWS_INSTALL_QA.md'],
    tests: ['packaging/windows/test-installer.ps1', 'obserp/internal/bundle/postgres_test.go',
      'packaging/windows/hoist-pnpm.test.mjs'],
  },
  {
    issue: 696, category: 'windows-linux', blockedBy: [470], title: 'Windows installer on the reported PC',
    owner: 'The reported PC installs the next release under its own Windows security policy.',
    sources: ['packaging/windows/obserp.nsi', 'packaging/windows/verify-signature.ps1', 'packaging/windows/smoke-bundle.ps1',
      'docs/obserp/WINDOWS_INSTALL_QA.md'],
    tests: ['packaging/windows/verify-signature.test.ps1', 'packaging/windows/test-installer.ps1', '.github/scripts/installer-proof.test.mjs'],
  },
  {
    issue: 198, category: 'windows-linux', blockedBy: [470], title: 'Features shipped in 1.5.x on Windows, macOS and Linux installed releases',
    owner: 'Installed-release feature smoke passes on all three operating systems.',
    sources: ['scripts/qa/installed-app.mjs', 'docs/qa/README.md'],
    tests: ['scripts/qa/installed-app.test.mjs'],
  },
];

// Classifies a mapped automated test so a renamed or non-test file cannot satisfy the matrix.
export function testKind(path) {
  const name = path.split('/').at(-1);
  if (name.endsWith('_test.go')) return 'go';
  if (path.startsWith('mobile/ios/RunnerTests/') && name.endsWith('Tests.swift')) return 'xctest';
  if (/\.test\.ts$/.test(name)) return 'vitest';
  if (path.startsWith('db/tests/') && name.endsWith('.sql')) return 'pgtap';
  if (/\.test\.mjs$/.test(name) || /^test[-_][\w.-]+\.mjs$/.test(name)) return 'node';
  if (/^test_[\w-]+\.py$/.test(name)) return 'python';
  if (/\.test\.ps1$/.test(name) || /^test-[\w.-]+\.ps1$/.test(name)) return 'powershell';
  return null;
}

function splitOutsideQuotes(text, separator) {
  const parts = [];
  let current = '';
  let quoted = false;
  for (const char of text) {
    if (char === '"') quoted = !quoted;
    if (!quoted && separator.test(char)) {
      if (current) parts.push(current);
      current = '';
    } else {
      current += char;
    }
  }
  if (current) parts.push(current);
  return parts;
}

// An OpenSSH ed25519 public key blob: string "ssh-ed25519" followed by a 32-byte key.
function ed25519Blob(encoded) {
  if (!/^[A-Za-z0-9+/]+={0,2}$/.test(encoded)) return null;
  const blob = Buffer.from(encoded, 'base64');
  if (blob.toString('base64') !== encoded || blob.length !== 51) return null;
  if (blob.readUInt32BE(0) !== 11 || blob.subarray(4, 15).toString('latin1') !== 'ssh-ed25519') return null;
  if (blob.readUInt32BE(15) !== 32) return null;
  return blob;
}

export function checkReleaseSigner(text) {
  for (const rawLine of String(text).split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || line.startsWith('#')) continue;
    const fields = splitOutsideQuotes(line, /\s/);
    const principals = (fields.shift() ?? '').split(',');
    const options = /^(ssh-|sk-|ecdsa-)/.test(fields[0] ?? '') ? [] : splitOutsideQuotes(fields.shift() ?? '', /,/);
    const [type, key] = fields;
    const namespaces = options.find(option => option.startsWith('namespaces='))?.slice('namespaces='.length).replace(/^"|"$/g, '');
    if (!principals.includes(SIGNER_PRINCIPAL) || options.includes('cert-authority')) continue;
    if (!namespaces?.split(',').includes(SIGNER_PRINCIPAL) || type !== 'ssh-ed25519') continue;
    const blob = ed25519Blob(key ?? '');
    if (!blob) continue;
    const fingerprint = `SHA256:${createHash('sha256').update(blob).digest('base64').replace(/=+$/, '')}`;
    return { ok: true, principal: SIGNER_PRINCIPAL, type, fingerprint };
  }
  return { ok: false, principal: SIGNER_PRINCIPAL, error: `no valid ${SIGNER_PRINCIPAL} ssh-ed25519 signer with namespaces="${SIGNER_PRINCIPAL}"` };
}

function countKinds(paths) {
  const counts = {};
  for (const path of paths) {
    const kind = testKind(path) ?? 'unrecognized';
    counts[kind] = (counts[kind] ?? 0) + 1;
  }
  return counts;
}

export function verifyReleaseReadiness(repoRoot) {
  const root = resolve(repoRoot);
  const isFile = path => {
    try { return statSync(join(root, path)).isFile(); } catch { return false; }
  };
  const failures = [];
  const evaluate = (entry, label) => {
    const missing = [...entry.sources, ...entry.tests].filter(path => !isFile(path));
    const unrecognizedTests = entry.tests.filter(path => !testKind(path));
    for (const path of missing) failures.push(`${label} #${entry.issue}: missing ${path}`);
    for (const path of unrecognizedTests) failures.push(`${label} #${entry.issue}: not an automated test ${path}`);
    const ok = entry.tests.length > 0 && missing.length === 0 && unrecognizedTests.length === 0;
    if (entry.tests.length === 0) failures.push(`${label} #${entry.issue}: no automated test mapped`);
    return { ...entry, ok, missing, unrecognizedTests, testKinds: countKinds(entry.tests) };
  };

  const prerequisites = PREREQUISITES.map(entry => evaluate(entry, 'prerequisite'));
  const items = ITEMS.map(entry => evaluate({ blockedBy: [], ...entry }, 'item'));

  let signer;
  try {
    signer = { path: SIGNERS_PATH, ...checkReleaseSigner(readFileSync(join(root, SIGNERS_PATH), 'utf8')) };
  } catch {
    signer = { path: SIGNERS_PATH, ok: false, principal: SIGNER_PRINCIPAL, error: 'file is missing or unreadable' };
  }
  if (!signer.ok) failures.push(`signer ${SIGNERS_PATH}: ${signer.error}`);

  const installers = INSTALLER_PATHS.map(path => ({ path, ok: isFile(path) }));
  for (const installer of installers) if (!installer.ok) failures.push(`installer: missing ${installer.path}`);

  let docText = '';
  try { docText = readFileSync(join(root, DOC_PATH), 'utf8'); } catch {}
  const missingIssues = docText
    ? [...PREREQUISITES, ...ITEMS].map(entry => entry.issue).filter(issue => !new RegExp(`#${issue}(?!\\d)`).test(docText))
    : [];
  const documentation = { path: DOC_PATH, ok: Boolean(docText) && missingIssues.length === 0, missingIssues };
  if (!docText) failures.push(`documentation: missing ${DOC_PATH}`);
  for (const issue of missingIssues) failures.push(`documentation: ${DOC_PATH} does not list #${issue}`);

  const testFiles = [...new Set([...prerequisites, ...items].flatMap(entry => entry.tests))];
  return {
    ok: failures.length === 0,
    prerequisites,
    items,
    signer,
    installers,
    documentation,
    summary: {
      prerequisites: `${prerequisites.filter(entry => entry.ok).length}/${prerequisites.length}`,
      items: `${items.filter(entry => entry.ok).length}/${items.length}`,
      testFiles: countKinds(testFiles),
    },
    failures,
  };
}

export function formatReport(report) {
  const status = entry => (entry.ok ? 'automated ok' : `AUTOMATED MISSING: ${[...entry.missing, ...entry.unrecognizedTests].join(', ')}`);
  const kinds = counts => Object.entries(counts).map(([kind, count]) => `${count} ${kind}`).join(', ');
  const lines = ['# Release readiness (#778)', '', `Prerequisites resolved in source: ${report.summary.prerequisites}`];
  for (const entry of report.prerequisites) {
    lines.push(`- [${entry.ok ? 'x' : ' '}] #${entry.issue} ${entry.title} (PR #${entry.resolvedBy}): ${status(entry)}`);
  }
  for (const [category, heading] of CATEGORIES) {
    lines.push('', `## ${heading}`);
    for (const entry of report.items.filter(item => item.category === category)) {
      const blocked = entry.blockedBy.length ? ` [needs ${entry.blockedBy.map(issue => `#${issue}`).join(', ')}]` : '';
      lines.push(`- [ ] #${entry.issue} ${entry.title}${blocked}`);
      lines.push(`  - owner: ${entry.owner}`);
      lines.push(`  - ${status(entry)} (${kinds(entry.testKinds)})`);
    }
  }
  lines.push('', `Release signer: ${report.signer.ok ? `${report.signer.principal} ${report.signer.type} ${report.signer.fingerprint}` : `FAIL ${report.signer.error}`}`);
  lines.push(`Installer scripts: ${report.installers.map(installer => `${installer.path} ${installer.ok ? 'ok' : 'MISSING'}`).join('; ')}`);
  lines.push(`Automated test files: ${kinds(report.summary.testFiles)}`);
  lines.push(`Items with automated coverage: ${report.summary.items}`);
  lines.push(report.ok ? 'Result: PASS. Owner device checks above remain manual.' : `Result: FAIL (${report.failures.length})`);
  for (const failure of report.failures) lines.push(`- ${failure}`);
  return `${lines.join('\n')}\n`;
}

const defaultRoot = fileURLToPath(new URL('../..', import.meta.url));

export function main(argv = process.argv.slice(2), { root = defaultRoot, stdout = process.stdout, stderr = process.stderr } = {}) {
  const unknown = argv.filter(arg => arg !== '--check' && arg !== '--json');
  if (unknown.length) {
    stderr.write(`Usage: node scripts/qa/release-readiness.mjs [--check] [--json]\nUnknown argument: ${unknown[0]}\n`);
    return 2;
  }
  const report = verifyReleaseReadiness(root);
  stdout.write(argv.includes('--json') ? `${JSON.stringify(report, null, 2)}\n` : formatReport(report));
  return argv.includes('--check') && !report.ok ? 1 : 0;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  process.exitCode = main();
}
