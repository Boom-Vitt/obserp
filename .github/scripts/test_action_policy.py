import json
from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
POLICY = ROOT / '.github/scripts/action-policy.rb'
SHA = 'a' * 40
PIN = f'actions/checkout@{SHA}'


class ActionPolicyTest(unittest.TestCase):
    def check(self, files):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for name, text in files.items():
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(text)
            return subprocess.run(['ruby', str(POLICY), directory], capture_output=True, text=True)

    def workflow(self, step, **files):
        return self.check({'.github/workflows/test.yml': (
            'permissions: {}\njobs:\n  test:\n    permissions: {contents: read}\n'
            '    runs-on: ubuntu-latest\n    steps:\n' + step
        ), **files})

    def test_repository_policy_and_permission_evidence(self):
        result = subprocess.run(['ruby', str(POLICY)], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        inventory = subprocess.run(['ruby', '-ryaml', '-rjson', '-e', '''
            rows = Dir['.github/workflows/*.{yml,yaml}'].sort.flat_map do |path|
              data = YAML.safe_load(File.read(path))
              data.fetch('jobs').map do |job, config|
                scopes = config.fetch('permissions', data.fetch('permissions'))
                [File.basename(path), job, scopes.sort.map { |k,v| "#{k}: #{v}" }.join(', ')]
              end
            end
            puts JSON.generate(rows)
        '''], cwd=ROOT, capture_output=True, text=True, check=True)
        doc = (ROOT / 'docs/compliance/ACTIONS-PERMISSIONS.md').read_text()
        for workflow, job, scopes in json.loads(inventory.stdout):
            self.assertIn(f'| `{workflow}` | `{job}` | {scopes or "none"} |', doc)

    def test_sha_and_local_reusable_workflow(self):
        self.assertEqual(self.workflow(f'      - uses: {PIN} # v5.1.0\n').returncode, 0)
        self.assertEqual(self.workflow('      - uses: ./tools/action\n').returncode, 0)
        result = self.check({'.github/workflows/test.yaml': (
            'permissions: {}\njobs:\n  reusable:\n    permissions: {contents: read}\n'
            '    uses: ./.github/workflows/build.yml\n'
        )})
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_tag_branch_short_sha_and_missing_version_are_rejected(self):
        for ref in ('actions/checkout@v5', 'actions/checkout@main',
                    'actions/checkout@aaaaaaa', f'actions/checkout@{SHA}a',
                    f'actions/checkout@{"g" * 40}', '${{ inputs.action }}'):
            with self.subTest(ref=ref):
                result = self.workflow(f'      - uses: "{ref}" # v5.1.0\n')
                self.assertNotEqual(result.returncode, 0)
                self.assertIn('immutable SHA', result.stderr)
        for comment in ('', ' # v5', ' # unrelated v5.1.0'):
            with self.subTest(comment=comment):
                self.assertNotEqual(self.workflow(f'      - uses: {PIN}{comment}\n').returncode, 0)

    def test_quoted_flow_and_multiline_yaml(self):
        for step in (f'      - "uses": \'{PIN}\' # v5.1.0\n',
                     f'      - {{uses: "{PIN}"}} # v5.1.0\n',
                     f'      - uses: >- # v5.1.0\n          {PIN}\n'):
            with self.subTest(step=step):
                result = self.workflow(step)
                # Multiline refs lack a comment on the scalar's final line.
                if '>- ' in step:
                    self.assertNotEqual(result.returncode, 0)
                else:
                    self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotEqual(self.workflow('      - {"uses": actions/checkout@v5}\n').returncode, 0)

    def test_external_reusable_workflow_and_docker_digest(self):
        for ref, valid in ((f'owner/repo/.github/workflows/build.yml@{SHA}', True),
                           ('owner/repo/.github/workflows/build.yml@main', False),
                           (f'docker://alpine@sha256:{"b" * 64}', True),
                           ('docker://alpine:latest', False)):
            result = self.workflow(f'      - uses: {ref} # v1.0.0\n')
            self.assertEqual(result.returncode == 0, valid, result.stderr)

    def test_composite_actions_anywhere_in_repository(self):
        for path in ('.github/actions/example/action.yml', 'tools/example/action.yaml'):
            for ref, valid in ((PIN, True), ('actions/checkout@v5', False)):
                with self.subTest(path=path, ref=ref):
                    result = self.workflow('      - run: echo ok\n', **{path: (
                        'name: Example\nruns:\n  using: composite\n  steps:\n'
                        f'    - uses: {ref} # v5.1.0\n'
                    )})
                    self.assertEqual(result.returncode == 0, valid, result.stderr)

    def test_script_strings_and_comments_are_not_references(self):
        result = self.workflow('      # uses: actions/checkout@v5\n'
                               '      - run: |\n          echo "uses: actions/checkout@v5"\n')
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_env_and_input_keys_named_uses_are_not_references(self):
        result = self.workflow('      - run: echo ok\n        env: {uses: harmless}\n'
                               '      - uses: ./tools/action\n        with: {uses: harmless}\n')
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_permissions_must_be_explicit_per_job(self):
        for text in ('jobs:\n  test:\n    permissions: {}\n',
                     'permissions: {contents: write}\njobs:\n  test:\n    permissions: {}\n',
                     'permissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n',
                     'permissions: {}\njobs:\n  test:\n    permissions: write-all\n'):
            result = self.check({'.github/workflows/test.yml': text})
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('permission', result.stderr)

    def test_release_workflow_has_no_exceptions(self):
        release = '.github/workflows/obserp-release.yml'
        original = (ROOT / release).read_text()
        self.assertEqual(self.check({release: original}).returncode, 0)
        pin = 'actions/checkout@fbc6f3992d24b796d5a048ff273f7fcc4a7b6c09 # v5.1.0'
        for text in (original.replace(pin, 'actions/checkout@v5', 1),
                     original.replace('permissions: {}', 'permissions: {contents: read}', 1),
                     original.replace('    permissions:\n      contents: read\n    timeout-minutes: 5\n',
                                      '    timeout-minutes: 5\n', 1)):
            self.assertNotEqual(original, text)
            self.assertNotEqual(self.check({release: text}).returncode, 0)

    def test_invalid_yaml_aliases_and_multiple_documents_fail_closed(self):
        for text in ('jobs: [', 'permissions: &grant {}\njobs:\n  test:\n    permissions: *grant\n',
                     'permissions: {}\njobs: {}\n---\nuses: actions/checkout@v5\n'):
            self.assertNotEqual(self.check({'.github/workflows/test.yml': text}).returncode, 0)


if __name__ == '__main__':
    unittest.main()
