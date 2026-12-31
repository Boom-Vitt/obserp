import contextlib
import base64
import csv
import hashlib
import io
import json
import os
import subprocess
import struct
import sys
import tempfile
import threading
import time
import unittest
import zlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest.mock import patch

from evals.thai_erp_bench.harness.client import Client, InferenceError, completion_url
from evals.thai_erp_bench.harness.metrics import RuntimeMemory, response_metrics
from evals.thai_erp_bench.harness.report import write_reports
from evals.thai_erp_bench.harness.runner import RunConfig, load_suite, main, run, validate_item


FIXTURES = Path(__file__).parent / "fixtures"
MANIFEST = FIXTURES / "manifest.json"


@contextlib.contextmanager
def mock_server(reply=None, status=200, raw=None, delay=0, redirect=None, truncated=False):
    requests = []

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_POST(self):
            requests.append((self.path, json.loads(self.rfile.read(int(self.headers["Content-Length"])))))
            time.sleep(delay)
            self.send_response(status)
            if redirect:
                self.send_header("Location", redirect)
            if truncated:
                self.send_header("Content-Length", "1000")
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            body = raw if raw is not None else json.dumps(reply if reply is not None else {
                "choices": [{"message": {"role": "assistant", "content": "ข้อความสมมติ"}}],
                "usage": {"prompt_tokens": 10, "completion_tokens": 3}}).encode()
            try:
                self.wfile.write(body)
            except (BrokenPipeError, ConnectionResetError):
                pass

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield "http://127.0.0.1:{}/v1".format(server.server_port), requests
    finally:
        server.shutdown()
        server.server_close()
        thread.join()


def config(url, **kwargs):
    return RunConfig(url, "synthetic-bench-model", "fixture", 1024, "mock", **kwargs)


class RunnerTests(unittest.TestCase):
    def test_smoke_image_is_a_valid_one_pixel_png(self):
        _, _, items = load_suite(MANIFEST)
        url = items[3]["messages"][0]["content"][1]["image_url"]["url"]
        raw = base64.b64decode(url.split(",", 1)[1])
        self.assertEqual(raw[:8], b"\x89PNG\r\n\x1a\n")
        offset, chunks = 8, {}
        while offset < len(raw):
            length = struct.unpack("!I", raw[offset:offset + 4])[0]
            body = raw[offset + 4:offset + 8 + length]
            self.assertEqual(zlib.crc32(body), struct.unpack("!I", raw[offset + 8 + length:offset + 12 + length])[0])
            chunks[body[:4]] = body[4:]
            offset += length + 12
        self.assertEqual(struct.unpack("!II", chunks[b"IHDR"][:8]), (1, 1))
        self.assertEqual(zlib.decompress(chunks[b"IDAT"]), b"\x00\xff\xff\xff")

    def test_five_items_and_extension_hooks(self):
        with mock_server() as (url, requests):
            records = run(MANIFEST, config(url), scorer=lambda item, output: {"status": "pass"},
                          fingerprint_hook=lambda: {"chip": "fixture-chip", "ram_bytes": 1024})
        self.assertEqual(len(records), 5)
        self.assertTrue(all(record["score"]["status"] == "pass" for record in records))
        self.assertTrue(all(record["fingerprint"]["chip"] == "fixture-chip" for record in records))
        self.assertTrue(all(path == "/v1/chat/completions" for path, _ in requests))
        self.assertEqual(requests[2][1]["tools"][0]["function"]["name"], "lookup_invoice")
        self.assertEqual(requests[2][1]["tool_choice"], "auto")
        self.assertTrue(requests[3][1]["messages"][0]["content"][1]["image_url"]["url"].startswith("data:image/png;base64,"))
        self.assertFalse(any("gold" in payload or payload["stream"] for _, payload in requests))
        metrics = records[0]["metrics"]
        self.assertEqual(metrics["completion_tokens"], 3)
        self.assertIsNone(metrics["decode_tokens_per_s"])
        self.assertIsNone(metrics["ttft_s"])
        self.assertIsNone(metrics["memory"]["runtime_peak_rss_bytes"])
        self.assertGreaterEqual(metrics["wall_time_s"], 0)

    def test_cli_help_and_smoke_outputs(self):
        module = "evals.thai_erp_bench.harness.runner"
        help_result = subprocess.run([sys.executable, "-m", module, "--help"], capture_output=True, text=True)
        self.assertEqual(help_result.returncode, 0)
        self.assertIn("--base-url", help_result.stdout)
        with tempfile.TemporaryDirectory() as directory, mock_server() as (url, requests):
            out = Path(directory) / "run"
            result = subprocess.run([sys.executable, "-m", module, "--base-url", url,
                                     "--model", "synthetic-bench-model", "--quant", "fixture", "--context-length", "1024",
                                     "--runtime", "mock", "--limit", "5", "--out", str(out)], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(len(requests), 5)
            records = [json.loads(line) for line in (out / "records.jsonl").read_text().splitlines()]
            self.assertEqual(len(records), 5)
            self.assertEqual(json.loads((out / "summary.json").read_text())["scores"], {"pending": 5})
            rows = list(csv.DictReader(io.StringIO((out / "summary.csv").read_text())))
            self.assertEqual(len(rows), 5)
            self.assertEqual(rows[0]["decode_tokens_per_s"], "")
            self.assertEqual(rows[0]["model"], "synthetic-bench-model")
            self.assertIn("Thinking mode: unspecified", (out / "summary.md").read_text())
            self.assertIn("| smoke-tax-1 |", (out / "summary.md").read_text())
            with self.assertRaises(FileExistsError):
                write_reports(records, out)

    def test_sanitized_errors_keep_all_records(self):
        cases = [(None, 503, "http_error"), ({"choices": []}, 200, "invalid_response"),
                 ({"error": "untrusted diagnostic"}, 200, "runtime_error")]
        for reply, status, expected in cases:
            with self.subTest(expected=expected), mock_server(reply, status=status) as (url, _):
                records = run(MANIFEST, config(url))
            self.assertEqual(len(records), 5)
            self.assertEqual(records[0]["error"]["class"], expected)
            self.assertNotIn("untrusted diagnostic", json.dumps(records))
            self.assertIsNone(records[0]["output"])

    def test_invalid_json_timeout_redirect_and_truncated(self):
        cases = [({"raw": b"not json"}, "invalid_json"),
                 ({"raw": b'{"value":NaN}'}, "invalid_json"),
                 ({"raw": b'{"choices":[{"message":{"content":"fixture","extra":1e999}}]}'}, "invalid_json"),
                 ({"delay": 0.1}, "timeout"),
                 ({"truncated": True}, "connection_error"),
                 ({"status": 307, "redirect": "https://example.invalid/"}, "http_error")]
        for options, expected in cases:
            with self.subTest(expected=expected), mock_server(**options) as (url, requests):
                with self.assertRaises(InferenceError) as failure:
                    Client(url, timeout=0.02 if "delay" in options else 1).complete({"messages": []})
                self.assertEqual(failure.exception.kind, expected)
                self.assertEqual(len(requests), 1)

    def test_url_policy_and_no_proxy(self):
        for value in ("http://example.invalid/v1", "http://127.0.0.1:99999", "http://localhost:bad",
                      "http://user:placeholder@127.0.0.1/v1", "http://127.0.0.1/v1?x=1",
                      "http://127.0.0.1/v1#x", "file:///tmp/fixture", "http://127.0.0.1/api"):
            with self.subTest(value=value), self.assertRaises(ValueError):
                completion_url(value)
        self.assertEqual(completion_url("http://localhost:1234"), "http://127.0.0.1:1234/v1/chat/completions")
        self.assertEqual(completion_url("http://[::1]:1234/v1/"), "http://[::1]:1234/v1/chat/completions")
        with patch.dict(os.environ, {"http_proxy": "http://192.0.2.1:1", "no_proxy": ""}), mock_server() as (url, _):
            self.assertIn("choices", Client(url).complete({"messages": []}))

    def test_deep_response_keeps_run_records(self):
        nested = b"[" * 10000 + b"0" + b"]" * 10000
        raw = b'{"choices":[{"message":{"content":"fixture","extra":' + nested + b'}}]}'
        with mock_server(raw=raw) as (url, _):
            records = run(MANIFEST, config(url), limit=2)
        self.assertEqual(len(records), 2)
        for record in records:
            if record["error"] is None:
                self.assertEqual(record["output"]["content"], "fixture")
            else:
                self.assertEqual(record["error"]["class"], "invalid_json")
        with tempfile.TemporaryDirectory() as directory:
            out = Path(directory) / "run"
            write_reports(records, out)
            self.assertEqual(len((out / "records.jsonl").read_text().splitlines()), 2)

    def test_hashes_limits_and_manifest_paths(self):
        version, digest, items = load_suite(MANIFEST)
        self.assertEqual((version, len(items)), ("smoke-v0", 5))
        self.assertEqual(load_suite(MANIFEST)[1], digest)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            raw = (FIXTURES / "smoke_items.jsonl").read_bytes()
            (root / "items.jsonl").write_bytes(raw)
            manifest = {"bench_version": "fixture", "files": [{"path": "items.jsonl", "sha256": "0" * 64}]}
            path = root / "manifest.json"
            path.write_text(json.dumps(manifest))
            with self.assertRaisesRegex(ValueError, "hash mismatch"):
                load_suite(path)
            manifest["files"][0]["sha256"] = hashlib.sha256(raw).hexdigest()
            manifest["files"][0]["path"] = "../items.jsonl"
            path.write_text(json.dumps(manifest))
            with self.assertRaisesRegex(ValueError, "within the suite"):
                load_suite(path)
        with mock_server() as (url, requests):
            self.assertEqual(len(run(MANIFEST, config(url), limit=1)), 1)
            self.assertEqual(len(requests), 1)

    def test_invalid_item_fails_before_any_network(self):
        cases = [{}, {"id": "a", "suite": "b", "messages": []},
                 {"id": "a", "suite": "b", "messages": [{"role": "user", "content": [{"type": "image_url", "image_url": {"url": "https://example.invalid/fake.png"}}]}]},
                 {"id": "a", "suite": "b", "messages": [{"role": "user", "content": "hi"}], "tools": [None]}]
        for item in cases:
            with self.subTest(item=item), self.assertRaises(ValueError):
                validate_item(item)

    def test_scoring_fail_and_error(self):
        with mock_server() as (url, _):
            fail = run(MANIFEST, config(url), limit=1, scorer=lambda item, output: {"status": "fail", "value": 0})
            broken = run(MANIFEST, config(url), limit=1, scorer=lambda item, output: {"status": "unknown"})
        self.assertEqual(fail[0]["score"]["status"], "fail")
        self.assertEqual(broken[0]["error"]["class"], "scoring_error")

    def test_scorer_cannot_rewrite_identity_or_raw_output(self):
        def scorer(item, output):
            item["id"] = "rewritten"
            output["content"] = "normalized"
            return {"status": "pass"}
        with mock_server() as (url, _):
            records = run(MANIFEST, config(url), limit=1, scorer=scorer)
        self.assertEqual(records[0]["item_id"], "smoke-tax-1")
        self.assertEqual(records[0]["output"]["content"], "ข้อความสมมติ")

    def test_cli_errors_write_records_and_configuration_does_not(self):
        with tempfile.TemporaryDirectory() as directory, mock_server(status=500, raw=b"untrusted diagnostic") as (url, requests):
            args = ["--base-url", url, "--model", "fixture", "--quant", "fixture", "--context-length", "1024",
                    "--runtime", "mock", "--limit", "1", "--out", str(Path(directory) / "failed")]
            with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
                self.assertEqual(main(args), 1)
                self.assertEqual(main(args), 2)
            self.assertTrue((Path(directory) / "failed/records.jsonl").is_file())
            self.assertEqual(len(requests), 1)

    def test_request_runtime_options(self):
        with mock_server() as (url, requests):
            run(MANIFEST, config(url, thinking="off", request_options={"chat_template_kwargs": {"enable_thinking": False}}), limit=1)
        self.assertEqual(requests[0][1]["chat_template_kwargs"], {"enable_thinking": False})
        self.assertEqual(requests[0][1]["seed"], 20261112)
        with self.assertRaises(ValueError):
            run(MANIFEST, config("http://127.0.0.1:1", request_options={"model": "override"}))


class MetricsTests(unittest.TestCase):
    def test_extreme_numbers_are_unknown_and_json_safe(self):
        from evals.thai_erp_bench.harness.runner import read_json
        for raw in ('{"nested":{"value":1e999}}', '{"nested":{"value":NaN}}'):
            with self.assertRaises(ValueError):
                read_json(raw)
        metrics = response_metrics({"usage": {"prompt_tokens": 10 ** 500},
                                    "timings": {"prompt_n": 1e308, "prompt_ms": 1e-322,
                                                "predicted_n": 1e308, "predicted_ms": 1e-308}}, 1)
        self.assertIsNone(metrics["prompt_tokens"])
        self.assertIsNone(metrics["prefill_tokens_per_s"])
        self.assertIsNone(metrics["decode_tokens_per_s"])
        json.dumps(metrics, allow_nan=False)

    def test_deep_fixture_json_has_controlled_result(self):
        from evals.thai_erp_bench.harness.runner import canonical, read_json
        raw = "[" * 10000 + "0" + "]" * 10000
        try:
            parsed = read_json(raw)
        except ValueError:
            return
        self.assertEqual(canonical(parsed).decode(), raw)

    def test_forwarded_native_nanosecond_timings(self):
        metrics = response_metrics({"prompt_eval_count": 12, "prompt_eval_duration": 2_000_000_000,
                                    "eval_count": 3, "eval_duration": 500_000_000}, 3)
        self.assertEqual(metrics["prompt_tokens"], 12)
        self.assertEqual(metrics["completion_tokens"], 3)
        self.assertEqual(metrics["prefill_tokens_per_s"], 6)
        self.assertEqual(metrics["decode_tokens_per_s"], 6)

    def test_runtime_timings_use_matching_counts(self):
        metrics = response_metrics({"usage": {"prompt_tokens": 100, "completion_tokens": 20},
                                    "timings": {"prompt_n": 10, "prompt_ms": 500, "predicted_n": 20, "predicted_ms": 2000}}, 10)
        self.assertEqual(metrics["prefill_tokens_per_s"], 20)
        self.assertEqual(metrics["decode_tokens_per_s"], 10)
        self.assertEqual(metrics["prompt_tokens"], 100)

    def test_missing_invalid_and_zero_timings_are_unknown(self):
        metrics = response_metrics({"usage": {"prompt_tokens": -1, "completion_tokens": True},
                                    "timings": {"prompt_n": 10, "prompt_ms": 0, "predicted_n": 2, "predicted_ms": float("nan")}}, 1)
        for key in ("prompt_tokens", "completion_tokens", "prefill_tokens_per_s", "decode_tokens_per_s"):
            self.assertIsNone(metrics[key])
            self.assertTrue(metrics["reasons"][key])

    def test_runtime_rss_sampling_is_explicit_and_null_safe(self):
        with patch("subprocess.run") as ps:
            ps.return_value.stdout = "42\n"
            with RuntimeMemory(100) as memory:
                pass
            self.assertEqual(memory.record()["runtime_peak_rss_bytes"], 42 * 1024)
            self.assertIn("GPU", memory.record()["reason"])
            ps.assert_called()
        with RuntimeMemory() as unavailable:
            pass
        self.assertIsNone(unavailable.record()["runtime_peak_rss_bytes"])


if __name__ == "__main__":
    unittest.main()
