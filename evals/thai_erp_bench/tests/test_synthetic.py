# SPDX-License-Identifier: Apache-2.0
import json
import re
import unittest

from evals.thai_erp_bench.data.generator.schema import DATA, query

FROZEN = DATA / "suites/v0"


class SyntheticTests(unittest.TestCase):
    def assert_invalid_tax_id(self, value):
        self.assertRegex(value, r"^000[0-9]{10}$")
        checksum = (11 - sum(int(d) * (13 - i) for i, d in enumerate(value[:12])) % 11) % 10
        self.assertNotEqual(int(value[-1]), checksum)

    def test_every_fixture_is_public_safe(self):
        forbidden = [rb"/Users/", rb"\b[A-Z0-9._%+-]+@[A-Z0-9.-]+\.[A-Z]{2,}\b", rb"[\w.-]+\.ts\.net",
                     rb"[\w.-]+\.gov\.th", rb"-----BEGIN .*PRIVATE KEY",
                     rb"\b(?:sk|ghp|github_pat)[_-][A-Za-z0-9]{15,}"]
        for path in (DATA / "suites").rglob("*"):
            if not path.is_file():
                continue
            if path.suffix not in {".json", ".jsonl", ".md"}:
                continue
            data = path.read_bytes()
            data = re.sub(rb"data:image/png;base64,[A-Za-z0-9+/=]+", b"<rendered-png>", data)
            for pattern in forbidden:
                self.assertIsNone(re.search(pattern, data, re.IGNORECASE), path.name)
            if path.suffix == ".jsonl":
                for line in data.decode("utf-8").splitlines():
                    self.assertTrue(json.loads(line)["synthetic"])
        for path in (FROZEN / "invoices").glob("*.gold.json"):
            gold = json.loads(path.read_text(encoding="utf-8"))
            self.assertTrue(gold["synthetic"])
            for party in (gold["seller"], gold["buyer"]):
                self.assertTrue(party["id"].startswith("SYN-"))
                self.assertIn("สังเคราะห์", party["name"])
                self.assert_invalid_tax_id(party["tax_id"])
        for customer in query(FROZEN / "erp.sqlite", "SELECT * FROM customers ORDER BY id"):
            self.assertTrue(customer["id"].startswith("SYN-"))
            self.assertIn("สังเคราะห์", customer["name"])
            self.assert_invalid_tax_id(customer["tax_id"])


if __name__ == "__main__":
    unittest.main()
