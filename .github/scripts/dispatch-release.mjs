import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

/** Authorize only an existing draft at the exact tag commit being executed. */
export async function dispatchReleaseTag({ tag = '', ref, sha, readRelease, readCommit }) {
  if (tag === '') return '';
  assert(/^boombignose-v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/.test(tag), 'release-tag must be boombignose-vX.Y.Z');
  assert(ref === `refs/tags/${tag}`, 'release-tag requires workflow dispatch --ref to the exact same existing tag');
  assert(/^[a-f0-9]{40}$/.test(sha), 'Invalid workflow source SHA');
  const commit = await readCommit(`refs/tags/${tag}`);
  assert(commit?.sha === sha, 'Live release tag differs from the workflow source SHA');
  const release = await readRelease(tag);
  assert(release?.tagName === tag && release.isDraft === true, 'release-tag must identify an existing draft release');
  return tag;
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const gh = args => JSON.parse(execFileSync('gh', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'] }));
  const tag = await dispatchReleaseTag({
    tag: process.env.DISPATCH_RELEASE_TAG ?? '', ref: process.env.WORKFLOW_REF, sha: process.env.EXPECTED_TARGET_SHA,
    readCommit: ref => gh(['api', `repos/${process.env.GH_REPO}/commits/${encodeURIComponent(ref)}`]),
    readRelease: tag => gh(['release', 'view', tag, '--repo', process.env.GH_REPO, '--json', 'tagName,isDraft']),
  });
  process.stdout.write(tag);
}
