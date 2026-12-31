import assert from 'node:assert/strict'
import test from 'node:test'
import { scanActions, scanGo, scanJavascript, scanWorkflow, scanWorkspace } from './source-scan.mjs'

const dynamicCall = ['ev', 'al('].join('')
const constructor = ['new ', 'Function('].join('')

test('flags dynamic code execution', () => {
  const findings = scanJavascript([
    { path: 'safe.js', text: 'const value = 1\n' },
    { path: 'bad.js', text: `const value = ${dynamicCall}'1')\nconst built = ${constructor}'return 1')\n` },
    { path: 'named.js', text: 'function evaluation(input) { return input }\n' },
  ])
  assert.deepEqual(findings.map((finding) => `${finding.rule}:${finding.path}:${finding.line}`), [
    'dynamic-code:bad.js:1',
    'dynamic-code:bad.js:2',
  ])
})

test('flags a non-literal shell command and allows a quoted one', () => {
  const findings = scanGo([
    { path: 'safe.go', text: 'exec.Command("/bin/sh", "-c", "exit 0")\n' },
    { path: 'bad.go', text: 'exec.Command("sh", "-c", command)\n' },
  ])
  assert.deepEqual(findings, [{ path: 'bad.go', line: 1, rule: 'shell-c-nonliteral' }])
})

test('flags untrusted workflow code and floating actions', () => {
  const unsafe = [
    'on:',
    '  pull_request_target:',
    'permissions: write-all',
    'jobs:',
    '  build:',
    '    steps:',
    '      - uses: actions/checkout@main',
    '        with:',
    '          ref: ${{ github.event.pull_request.head.sha }}',
    '      - uses: actions/setup-node',
  ].join('\n')
  const rules = scanWorkflow('unsafe.yml', unsafe).map((finding) => finding.rule)
  assert.deepEqual(rules, ['untrusted-checkout', 'write-all', 'floating-action', 'unpinned-action'])
})

test('allows a pull_request_target workflow that does not check out the pull request head', () => {
  const workflow = [
    'on:',
    '  pull_request_target:',
    'jobs:',
    '  areas:',
    '    steps:',
    '      - uses: actions/github-script@v8',
    '      - uses: ./.github/workflows/local.yml',
  ].join('\n')
  assert.deepEqual(scanActions([{ path: 'summary.yml', text: workflow }]), [])
})

test('runner routing trust comparisons are not a pull request head checkout', () => {
  const routing = "runs-on: ${{ fromJSON(((github.event_name == 'pull_request' || github.event_name == 'pull_request_target') && github.event.pull_request.head.repo.full_name == github.repository) && '[\"self-hosted\"]' || '[\"ubuntu-latest\"]') }}"
  const env = '          PR_HEAD_SHA: ${{ github.event.pull_request.head.sha }}'
  assert.deepEqual(scanWorkflow('review.yml', ['on:', '  pull_request:', 'jobs:', '  review:', `    ${routing}`, env].join('\n')), [])
  assert.deepEqual(scanWorkflow('areas.yml', ['on:', '  pull_request_target:', 'jobs:', '  areas:', `    ${routing}`].join('\n')), [])
  for (const checkout of ['ref: ${{ github.event.pull_request.head.sha }}', 'repository: ${{ github.event.pull_request.head.repo.full_name }}']) {
    const unsafe = ['on:', '  pull_request_target:', 'jobs:', '  build:', `    ${routing}`, `          ${checkout}`].join('\n')
    assert.deepEqual(scanWorkflow('unsafe.yml', unsafe).map((finding) => finding.rule), ['untrusted-checkout'])
  }
  const built = ['new ', 'Function('].join('') + "'return 1')"
  assert.equal(scanJavascript([{ path: '.github/scripts/other.test.mjs', text: built }]).length, 1)
})

test('the current tree passes the local source rules', () => {
  assert.deepEqual(scanWorkspace('.', 'javascript-typescript'), [])
  assert.deepEqual(scanWorkspace('.', 'go'), [])
  assert.deepEqual(scanWorkspace('.', 'actions'), [])
})
