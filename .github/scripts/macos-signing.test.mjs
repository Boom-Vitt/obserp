// Drives packaging/macos/sign.sh and ci-keychain.sh against recording stubs of
// the Apple tools, so the signing order and the fallbacks are checked on any host.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const repo = fileURLToPath(new URL('../..', import.meta.url)).replace(/\/$/, '');
const stub = `#!/bin/sh
tool=$(basename "$0")
echo "$tool $*" >> "$STUB_LOG"
case "$tool" in
  file)
    for f in "$@"; do
      case "$f" in
        *.txt) echo "$f: ASCII text" ;;
        *universal) printf '%s: Mach-O universal binary with 2 architectures: [x86_64:Mach-O 64-bit executable x86_64] [arm64]\\n%s (for architecture x86_64):\\tMach-O 64-bit executable x86_64\\n%s (for architecture arm64):\\tMach-O 64-bit executable arm64\\n' "$f" "$f" "$f" ;;
        *) echo "$f:   Mach-O 64-bit executable arm64" ;;
      esac
    done ;;
  codesign) case "$*" in -dv*) echo "TeamIdentifier=TEAM123456" >&2 ;; esac ;;
  xcrun) case "$*" in "notarytool submit"*) printf 'Submission ID received\\n  id: sub-1\\n  status: %s\\n' "\${STUB_NOTARY_STATUS:-Accepted}" ;; esac ;;
  spctl) printf 'accepted\\nsource=%s\\norigin=Developer ID Application: Example Co (TEAM123456)\\n' "\${STUB_SOURCE:-Notarized Developer ID}" >&2; exit "\${STUB_SPCTL_EXIT:-0}" ;;
  security)
    case "$*" in
      find-identity*) echo '1) ABCDEF "'"\${STUB_IDENTITY:-Developer ID Application}"': Example Co (TEAM123456)"' ;;
      "list-keychains -d user") echo '    "/tmp/login.keychain-db"' ;;
    esac ;;
esac
`;

function sandbox(t) {
  const dir = mkdtempSync(join(tmpdir(), 'macos-signing-test-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  mkdirSync(join(dir, 'bin'));
  for (const tool of ['file', 'codesign', 'xcrun', 'spctl', 'security']) {
    writeFileSync(join(dir, 'bin', tool), stub);
    chmodSync(join(dir, 'bin', tool), 0o755);
  }
  const env = { PATH: `${join(dir, 'bin')}:${process.env.PATH}`, STUB_LOG: join(dir, 'log'), RUNNER_TEMP: dir, GITHUB_ENV: join(dir, 'github-env') };
  writeFileSync(env.STUB_LOG, '');
  writeFileSync(env.GITHUB_ENV, '');
  return { dir, env, calls: () => readFileSync(env.STUB_LOG, 'utf8').split('\n').filter(Boolean) };
}

function sign(t, extra) {
  const box = sandbox(t);
  const app = join(box.dir, 'obserp.app');
  for (const path of ['Contents/MacOS/obserp', 'Contents/MacOS/obserp-cli', 'Contents/Resources/bundle/node', 'Contents/Resources/bundle/lib/universal', 'Contents/Resources/bundle/erp/notes.txt']) {
    mkdirSync(dirname(join(app, path)), { recursive: true });
    writeFileSync(join(app, path), 'x');
  }
  const script = `set -eu\nroot=$1\n. "$root/packaging/macos/sign.sh"\nsign_app "$2"\nseal_dmg "$3"\necho "notarized=$macos_notarized"\n`;
  const run = spawnSync('sh', ['-c', script, 'sh', repo, app, join(box.dir, 'obserp.dmg')], { env: { ...box.env, ...extra }, encoding: 'utf8' });
  const calls = box.calls();
  return { ...run, app, calls, signs: calls.filter(line => line.startsWith('codesign --force')), apple: calls.filter(line => /^(xcrun|spctl) /.test(line)) };
}

const developerId = { MACOS_SIGN_IDENTITY: 'Developer ID Application', MACOS_SIGN_KEYCHAIN: '/tmp/ci keychain', APPLE_TEAM_ID: 'TEAM123456' };
const apiKey = { APPLE_API_KEY_PATH: '/tmp/key.p8', APPLE_API_KEY_ID: 'KEYID', APPLE_API_ISSUER_ID: 'issuer-uuid' };

test('without an identity every Mach-O is ad-hoc signed and nothing is sent to Apple', t => {
  const run = sign(t, {});
  assert.equal(run.status, 0, run.stderr);
  assert.equal(run.signs.length, 5);
  for (const line of run.signs) assert.match(line, /^codesign --force --sign - \S+$/);
  assert.deepEqual(run.apple, []);
  assert.match(run.stdout, /notarized=$/m);
});

test('Developer ID signs inside-out with the hardened runtime, then notarizes and staples the image', t => {
  const run = sign(t, { ...developerId, ...apiKey });
  assert.equal(run.status, 0, run.stderr);
  const targets = run.signs.map(line => line.split(' ').at(-1).replace(`${run.app}/`, ''));
  assert.deepEqual(targets.slice(0, 2).sort(), ['Contents/Resources/bundle/lib/universal', 'Contents/Resources/bundle/node']);
  assert.deepEqual(targets.slice(2), ['Contents/MacOS/obserp', 'Contents/MacOS/obserp-cli', run.app, join(dirname(run.app), 'obserp.dmg')]);
  for (const line of run.signs.slice(0, 5)) assert.match(line, /--sign Developer ID Application --keychain \/tmp\/ci keychain --timestamp --options runtime/);
  assert.doesNotMatch(run.signs[5], /--options runtime/);
  assert.match(run.signs[5], /--timestamp/);
  // Microphone and camera go to the window executable and the app seal only; node keeps its JIT entitlement.
  const entitled = Object.fromEntries(run.signs.filter(line => line.includes('--entitlements'))
    .map(line => [line.split(' ').at(-1).replace(`${run.app}/`, ''), line.match(/--entitlements \S+\/packaging\/macos\/(\S+)/)[1]]));
  assert.deepEqual(entitled, { 'Contents/Resources/bundle/node': 'node.entitlements', 'Contents/MacOS/obserp': 'app.entitlements', [run.app]: 'app.entitlements' });
  const granted = readFileSync(join(repo, 'packaging/macos/app.entitlements'), 'utf8').match(/<key>[^<]+<\/key>/g);
  assert.deepEqual(granted, ['<key>com.apple.security.device.audio-input</key>', '<key>com.apple.security.device.camera</key>']);
  const plist = readFileSync(join(repo, 'packaging/macos/make-dmg.sh'), 'utf8');
  for (const key of ['NSMicrophoneUsageDescription', 'NSCameraUsageDescription']) assert.match(plist, new RegExp(`<key>${key}</key><string>[^<]+</string>`));
  assert.match(run.apple[0], /^xcrun notarytool submit \S+obserp\.dmg --key \/tmp\/key\.p8 --key-id KEYID --issuer issuer-uuid --wait/);
  assert.match(run.apple[1], /^xcrun stapler staple /);
  assert.match(run.apple[2], /^xcrun stapler validate /);
  assert.match(run.apple[3], /^spctl -a -vvv -t open --context context:primary-signature /);
  assert.match(run.stdout, /source=Notarized Developer ID/);
  assert.doesNotMatch(run.stdout + run.stderr, /Example Co/);
  assert.match(run.stdout, /notarized=1/);
});

test('a keychain profile replaces the API key', t => {
  const run = sign(t, { ...developerId, MACOS_NOTARY_PROFILE: 'notary' });
  assert.equal(run.status, 0, run.stderr);
  assert.match(run.apple[0], /^xcrun notarytool submit \S+ --keychain-profile notary --wait/);
});

test('Developer ID without notary credentials signs but does not claim notarization', t => {
  const run = sign(t, developerId);
  assert.equal(run.status, 0, run.stderr);
  assert.equal(run.signs.length, 6);
  assert.deepEqual(run.apple, []);
  assert.match(run.stderr, /NOT notarized/);
  assert.match(run.stdout, /notarized=$/m);
});

test('trusted signing rejects an absent or ad-hoc identity before signing', t => {
  for (const identity of [undefined, '-']) {
    const run = sign(t, { ...apiKey, REQUIRE_TRUSTED_SIGNING: '1', ...(identity && { MACOS_SIGN_IDENTITY: identity }) });
    assert.notEqual(run.status, 0);
    assert.match(run.stderr, /Trusted signing requires MACOS_SIGN_IDENTITY/);
    assert.deepEqual(run.calls, []);
  }
});

test('trusted Developer ID signing rejects missing or incomplete notary credentials before signing', t => {
  for (const notary of [{}, { APPLE_API_KEY_PATH: '/tmp/key.p8' }, { APPLE_API_KEY_ID: 'KEYID' }]) {
    const run = sign(t, { ...developerId, ...notary, REQUIRE_TRUSTED_SIGNING: '1' });
    assert.notEqual(run.status, 0);
    assert.match(run.stderr, /Trusted signing requires a notary profile/);
    assert.deepEqual(run.calls, []);
  }
});

test('trusted signing accepts either complete notary configuration and checks the stapled image', t => {
  for (const notary of [apiKey, { MACOS_NOTARY_PROFILE: 'notary' }]) {
    const run = sign(t, { ...developerId, ...notary, REQUIRE_TRUSTED_SIGNING: '1' });
    assert.equal(run.status, 0, run.stderr);
    assert.match(run.stdout, /notarized=1/);
    assert(run.apple.some(line => line.startsWith('xcrun stapler validate ')));
    assert(run.apple.some(line => line.startsWith('spctl -a -vvv -t open --context context:primary-signature ')));
  }
});

test('Gatekeeper failure rejects a trusted image even when its output names Notarized Developer ID', t => {
  const run = sign(t, { ...developerId, ...apiKey, REQUIRE_TRUSTED_SIGNING: '1', STUB_SPCTL_EXIT: '3' });
  assert.notEqual(run.status, 0);
  assert.match(run.stdout, /source=Notarized Developer ID/);
  assert.match(run.stderr, /Gatekeeper did not accept/);
  assert.doesNotMatch(run.stdout, /notarized=1/);
});

test('a rejected notarization, an unaccepted image or a foreign team fails the build', t => {
  const rejected = sign(t, { ...developerId, ...apiKey, STUB_NOTARY_STATUS: 'Invalid' });
  assert.notEqual(rejected.status, 0);
  assert(rejected.apple.some(line => line.startsWith('xcrun notarytool log sub-1 ')));
  assert(!rejected.apple.some(line => line.includes('stapler')));
  assert.notEqual(sign(t, { ...developerId, ...apiKey, STUB_SOURCE: 'Unnotarized Developer ID' }).status, 0);
  const foreign = sign(t, { ...developerId, ...apiKey, APPLE_TEAM_ID: 'OTHERTEAM1' });
  assert.notEqual(foreign.status, 0);
  assert.deepEqual(foreign.apple, []);
});

const secrets = {
  MACOS_CERT_P12_BASE64: Buffer.from('fake p12').toString('base64'), MACOS_CERT_PASSWORD: 'fake-password',
  APPLE_API_KEY_P8_BASE64: Buffer.from('fake p8').toString('base64'), APPLE_API_KEY_ID: 'KEYID',
  APPLE_API_ISSUER_ID: 'issuer-uuid', APPLE_TEAM_ID: 'TEAM123456',
};
function keychain(t, extra) {
  const box = sandbox(t);
  const run = spawnSync('sh', [join(repo, 'packaging/macos/ci-keychain.sh')], { env: { ...box.env, ...extra }, encoding: 'utf8' });
  return { ...run, ...box, exported: readFileSync(box.env.GITHUB_ENV, 'utf8') };
}

test('CI without signing secrets stays ad-hoc and touches no keychain', t => {
  const run = keychain(t, {});
  assert.equal(run.status, 0, run.stderr);
  assert.equal(run.exported, '');
  assert.deepEqual(run.calls(), []);
});

test('CI with incomplete signing secrets fails and names what is missing', t => {
  const { APPLE_API_ISSUER_ID: _, ...partial } = secrets;
  const run = keychain(t, partial);
  assert.notEqual(run.status, 0);
  assert.match(run.stderr, /missing: APPLE_API_ISSUER_ID$/m);
  assert.equal(run.exported, '');
  assert.deepEqual(run.calls(), []);
});

test('trusted CI signing rejects absent or incomplete secrets before touching a keychain', t => {
  const configurations = [{}, ...Object.keys(secrets).map(missing => Object.fromEntries(Object.entries(secrets).filter(([name]) => name !== missing)))];
  for (const credentials of configurations) {
    const run = keychain(t, { ...credentials, REQUIRE_TRUSTED_SIGNING: '1' });
    assert.notEqual(run.status, 0);
    assert.match(run.stderr, /Signing secrets are incomplete; missing:/);
    assert.equal(run.exported, '');
    assert.deepEqual(run.calls(), []);
  }
});

test('trusted CI signing accepts complete secrets', t => {
  const run = keychain(t, { ...secrets, REQUIRE_TRUSTED_SIGNING: '1' });
  assert.equal(run.status, 0, run.stderr);
  assert.match(run.exported, /^MACOS_SIGN_IDENTITY=Developer ID Application$/m);
  assert.doesNotMatch(run.stdout + run.stderr, /Example Co|fake-password/);
});

test('CI with all signing secrets imports into a temporary keychain and exports the signing settings', t => {
  const run = keychain(t, secrets);
  assert.equal(run.status, 0, run.stderr);
  const keychainPath = join(run.dir, 'signing.keychain-db');
  assert.equal(run.exported, `MACOS_SIGN_IDENTITY=Developer ID Application\nMACOS_SIGN_KEYCHAIN=${keychainPath}\nAPPLE_API_KEY_PATH=${join(run.dir, 'notary-key.p8')}\n`);
  assert.equal(readFileSync(join(run.dir, 'notary-key.p8'), 'utf8'), 'fake p8');
  assert(!existsSync(join(run.dir, 'developer-id.p12')));
  const calls = run.calls();
  assert(calls.some(line => line.startsWith('security import ') && line.includes(`-k ${keychainPath}`)));
  assert(calls.includes(`security list-keychains -d user -s ${keychainPath} /tmp/login.keychain-db`));
  assert.doesNotMatch(run.stdout + run.stderr, /Example Co|fake-password/);
});

test('CI rejects a certificate that is not a Developer ID Application identity', t => {
  const run = keychain(t, { ...secrets, STUB_IDENTITY: 'Apple Development' });
  assert.notEqual(run.status, 0);
  assert.equal(run.exported, '');
});
