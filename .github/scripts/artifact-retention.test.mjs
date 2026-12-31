import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import test from 'node:test'

const workflowDir = new URL('../workflows/', import.meta.url)

function uploadBlocks(text) {
  const lines = text.split('\n')
  const blocks = []
  for (let index = 0; index < lines.length; index += 1) {
    if (!/uses:\s*(?:actions\/upload-artifact@|\.\/\.github\/actions\/store-artifact\s*$)/.test(lines[index])) continue
    let start = index
    while (start > 0 && !/^\s*- /.test(lines[start])) start -= 1
    const indent = lines[start].match(/^\s*/)[0].length
    const block = []
    for (let next = start; next < lines.length; next += 1) {
      if (next > start && /^\s*- /.test(lines[next]) && lines[next].match(/^\s*/)[0].length <= indent) break
      if (next > start && /^ {0,2}[A-Za-z0-9-]+:\s*$/.test(lines[next])) break
      block.push(lines[next])
    }
    blocks.push(block.join('\n'))
  }
  return blocks
}

function blockNamed(blocks, name) {
  return blocks.find((block) => new RegExp(`^\\s*name:\\s*${name}\\s*$`, 'm').test(block))
}

test('every artifact upload sets retention-days and compresses', () => {
  const names = readdirSync(workflowDir).filter((name) => name.endsWith('.yml'))
  assert.ok(names.length > 10)
  const problems = []
  const stores = {}
  for (const name of names) {
    const text = readFileSync(new URL(name, workflowDir), 'utf8')
    const count = (text.match(/uses: \.\/\.github\/actions\/store-artifact\n/g) ?? []).length
    if (count) stores[name] = count
    const header = text.split(/^jobs:/m)[0]
    const branchRun = /\bpull_request:/.test(header) || (/\bpush:/.test(header) && /branches:/.test(header))
    for (const block of uploadBlocks(text)) {
      const retention = block.match(/retention-days:\s*(.+)/)
      if (!retention) {
        problems.push(`${name} upload is missing retention-days`)
        continue
      }
      const value = retention[1].trim()
      if (!/compression-level:\s*9\b/.test(block)) problems.push(`${name} upload is missing compression-level 9`)
      const numbers = [...value.matchAll(/\d+/g)].map((match) => Number(match[0]))
      if (numbers.some((number) => number > 30)) problems.push(`${name} retention exceeds 30: ${value}`)
      if (value.startsWith('${{')) {
        if (branchRun && !value.includes('|| 3')) problems.push(`${name} branch upload must fall back to 3 days`)
        continue
      }
      const days = Number(value)
      if (!Number.isInteger(days) || days < 1 || days > 30) problems.push(`${name} invalid retention ${value}`)
      if (branchRun && days !== 3) problems.push(`${name} pull request or branch push retention must be 3, got ${days}`)
    }
  }
  assert.deepEqual(problems, [])
  assert.deepEqual(stores, {
    'obserp-installers.yml': 10,
    'obserp-pr-bundles.yml': 1,
    'obserp-release.yml': 1,
    'obserp.yml': 1,
  })
})

test('pull requests skip large bundles and installers unless a later job verifies the bundle', () => {
  const reusable = readFileSync(new URL('obserp-installers.yml', workflowDir), 'utf8')
  const blocks = uploadBlocks(reusable)
  for (const [artifact, input] of [
    ['windows-bundle', 'publish-windows-bundle'],
    ['macos-bundle', 'publish-macos-bundle'],
    ['linux-bundle', 'publish-linux-bundle'],
  ]) {
    const block = blockNamed(blocks, artifact)
    assert.ok(block, artifact)
    assert.match(block, /github\.event_name != 'pull_request'/)
    assert.match(block, new RegExp(`inputs\\.${input}`))
  }
  for (const artifact of ['windows-setup', 'macos-dmg', 'linux-tarball']) {
    const block = blockNamed(blocks, artifact)
    assert.ok(block, artifact)
    assert.match(block, /github\.event_name != 'pull_request'/)
  }
  assert.match(reusable, /\|\| 3 \}\}/)
  assert.match(reusable, /> 30 && 30/)
  // #708 moved the pull request callers into pr-ci.yml. CI is macOS-only (2026-11-24): a pull request publishes
  // only the macOS bundle, which stays in the Mac's local store for the installers' own macos-smoke job.
  const ci = readFileSync(new URL('pr-ci.yml', workflowDir), 'utf8')
  assert.doesNotMatch(ci, /publish-(linux|windows)-bundle/)
  assert.match(ci, /publish-macos-bundle: true/)
  assert.match(reusable, /macos-smoke:[\s\S]*?\.\/\.github\/actions\/fetch-artifact\n[\s\S]*?name: macos-bundle/)
})
