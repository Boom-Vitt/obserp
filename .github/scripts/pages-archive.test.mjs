import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { linkSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';

test('Pages archive contains public files and flattens links on BSD and GNU tar', () => {
  const root = mkdtempSync(join(tmpdir(), 'pages-archive-'));
  try {
    mkdirSync(join(root, 'site')); mkdirSync(join(root, 'temp'));
    writeFileSync(join(root, 'site/index.html'), 'fixture');
    writeFileSync(join(root, 'site/.hidden'), 'excluded');
    linkSync(join(root, 'site/index.html'), join(root, 'site/hard.html'));
    symlinkSync('index.html', join(root, 'site/link.html'));
    const source = readFileSync(new URL('../workflows/pages.yml', import.meta.url), 'utf8');
    const script = source.match(/- name: Archive Pages with portable tar\n        run: \|\n((?:          .*\n)+)/)[1].replace(/^          /gm, '');
    execFileSync('sh', ['-eu', '-c', script], { cwd: root, env: { ...process.env, RUNNER_TEMP: join(root, 'temp') } });
    const archive = join(root, 'temp/artifact.tar');
    const listing = execFileSync('tar', ['-tf', archive], { encoding: 'utf8' });
    for (const name of ['index.html', 'hard.html', 'link.html']) assert.ok(listing.includes(name));
    assert.ok(!listing.includes('.hidden'));
    const detailed = execFileSync('tar', ['-tvf', archive], { encoding: 'utf8' });
    assert.doesNotMatch(detailed, / -> | link to | links to /);
  } finally { rmSync(root, { recursive: true, force: true }); }
});
