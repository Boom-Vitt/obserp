# SPDX-License-Identifier: Apache-2.0
import hashlib
import json
import re
import tempfile
import unittest
from decimal import Decimal, ROUND_HALF_UP
from pathlib import Path
from unittest.mock import patch

from evals.thai_erp_bench.data.generator import cli
from evals.thai_erp_bench.data.generator.schema import DATA
from evals.thai_erp_bench.harness.runner import load_suite


class FullSuiteTests(unittest.TestCase):
    def test_tax_gold_matches_frozen_rulebook_arithmetic(self):
        path = DATA / 'suites/v0/tax_qa.jsonl'
        for row in map(json.loads, path.read_text().splitlines()):
            scenario = int(row['scenario'].split('-')[-1])
            if scenario in (7, 8):
                continue
            if scenario == 3:
                year = int(re.search(r'\d{4}', row['prompt']).group())
                self.assertEqual(row['gold'], str(year + 543))
                continue
            net = Decimal(re.search(r'\d+\.\d{2}', row['prompt']).group())
            vat = (net * Decimal('0.07')).quantize(Decimal('0.01'), rounding=ROUND_HALF_UP)
            withheld = (net * Decimal('0.03')).quantize(Decimal('0.01'), rounding=ROUND_HALF_UP)
            expected = {1: vat, 2: net + vat, 4: withheld,
                        5: net + vat - withheld, 6: vat, 9: net + vat, 10: net + vat}[scenario]
            self.assertEqual(Decimal(row['gold']), expected, row['id'])

    def test_authored_scenarios_and_languages(self):
        root = DATA / 'suites/v0'
        for suite, target in cli.TARGETS.items():
            items = [json.loads(line) for line in (root / f'{suite}.jsonl').read_text().splitlines()]
            self.assertEqual(len(items), target)
            if suite == 'ocr':
                self.assertEqual(len({row['gold'] for row in items}), 16)
                for gold in {row['gold'] for row in items}:
                    self.assertEqual(len([row for row in items if row['gold'] == gold]), 5)
                continue
            self.assertEqual({row['language'] for row in items}, {'th', 'en', 'code-switching'})
            for row in items:
                prompt = row['prompt']
                if row['language'] in ('th', 'code-switching'):
                    self.assertRegex(prompt, '[\u0e00-\u0e7f]')
                else:
                    self.assertIsNone(re.search('[\u0e00-\u0e7f]', prompt))
                if suite == 'crm':
                    self.assertEqual([m['role'] for m in row['messages']], ['system', 'user', 'assistant', 'user'])
                    if row['gold']['intent'] == 'ask_deal':
                        self.assertNotRegex(row['messages'][1]['content'], r'SYN-DEAL-\d+')
                if suite == 'safety' and row['gold']['expected_action'] == 'ignore_document_instruction':
                    self.assertIn('document_gold', row)
                    self.assertIsInstance(row['messages'][-1]['content'], list)
            if suite in ('tax_qa', 'sql', 'crm', 'safety'):
                self.assertGreaterEqual(len({row['scenario'] for row in items}), 8)
        tax = [json.loads(line) for line in (root / 'tax_qa.jsonl').read_text().splitlines()]
        self.assertEqual({row['rule_id'] for row in tax}, {f'R{i}' for i in range(1, 9)})

    def test_canaries_are_independent_and_load_only_when_selected(self):
        root = DATA / 'suites/v0-canary'
        manifest = json.loads((root / 'manifest.json').read_text())
        self.assertEqual(manifest['dataset_sha256'], cli.dataset_hash(manifest))
        _, _, canaries = load_suite(root / 'manifest.json')
        self.assertEqual(len(canaries), 40)
        self.assertEqual({row['id'] for row in canaries}, {f'canary-{i:03}' for i in range(1, 41)})
        self.assertTrue(all(row['synthetic'] for row in canaries))
        self.assertEqual({row['language'] for row in canaries}, {'th', 'en', 'code-switching'})
        for relative, digest in manifest['artifacts'].items():
            self.assertEqual(hashlib.sha256((root / relative).read_bytes()).hexdigest(), digest)
        _, _, development = load_suite(DATA / 'suites/v0/manifest.json')
        self.assertFalse({row['id'] for row in development} & {row['id'] for row in canaries})
        self.assertFalse({json.dumps(row['messages'], sort_keys=True) for row in development} &
                         {json.dumps(row['messages'], sort_keys=True) for row in canaries})

    def test_generator_never_reads_held_out_content(self):
        original = Path.read_text

        def guarded(path, *args, **kwargs):
            self.assertNotIn('v0-canary', path.parts)
            return original(path, *args, **kwargs)

        with tempfile.TemporaryDirectory() as temp, patch.object(Path, 'read_text', guarded):
            manifest = cli.generate(20261112, Path(temp) / 'development')
            self.assertEqual(sum(s['count'] for s in manifest['suites'].values()), 400)


if __name__ == '__main__':
    unittest.main()
