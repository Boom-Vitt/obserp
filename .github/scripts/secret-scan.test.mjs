import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const workflow = readFileSync(new URL('../workflows/secret-scan.yml', import.meta.url), 'utf8');
const block = workflow.match(/      - name: Scan repository history\n        run: \|\n((?:          .*\n?)+)/)?.[1];
assert.ok(block, 'Missing repository history scan');
const script = block.split('\n').map(line => line.slice(10)).join('\n');

for (const event of ['pull_request', 'push', 'schedule', 'workflow_dispatch']) {
  test(`secret scan keeps redaction and the intended history scope for ${event}`, () => {
    const result = spawnSync('bash', ['-e', '-c', script.replace('"$RUNNER_TEMP/gitleaks/gitleaks"', 'printf "%s\\n"')], {
      env: { ...process.env, GITHUB_EVENT_NAME: event }, encoding: 'utf8',
    });
    assert.equal(result.status, 0, result.stderr);
    const args = result.stdout.trim().split('\n');
    assert.deepEqual(args, ['detect', '--source', '.', '--config', '.gitleaks.toml', '--redact',
      ...(event === 'pull_request' ? ['--log-opts=HEAD'] : [])]);
  });
}
