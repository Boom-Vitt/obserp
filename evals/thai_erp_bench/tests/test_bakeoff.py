from http.server import BaseHTTPRequestHandler, HTTPServer
import json
from pathlib import Path
import tempfile
import threading
import unittest

from evals.thai_erp_bench.harness.bakeoff import (
    CANDIDATE_MODELS,
    build_corpus,
    load_catalog_models,
    main as bakeoff_main,
    resolve_served_model,
    run_bakeoff,
    score_response,
)


class ThaiErpBakeoffTests(unittest.TestCase):
    def test_catalog_contains_all_five_bakeoff_models(self):
        catalog = load_catalog_models()
        for model_id in CANDIDATE_MODELS:
            self.assertIn(model_id, catalog)
            entry = catalog[model_id]
            self.assertEqual(entry.get("license"), "Apache-2.0")
            self.assertEqual(entry.get("format"), "GGUF")
            self.assertEqual(entry.get("status"), "provisional")

        qwen = catalog["qwen3.5:9b-q4_k_m"]
        self.assertEqual(qwen.get("bakeoffStatus"), "measured")
        runs = qwen.get("measuredRuns", [])
        self.assertEqual(len(runs), 1)
        self.assertEqual(runs[0]["measurementMode"], "live-ollama-bench")
        self.assertEqual(runs[0]["model_id"], "qwen3.5:9b-q4_k_m")
        self.assertEqual(runs[0]["cases"], 50)
        self.assertGreater(runs[0]["p95_ms"], 0)
        self.assertGreater(runs[0]["measured_peak_memory"], 0)
        self.assertGreater(runs[0]["measured_tokens_per_sec_decode"], 0)

        for pending_id in ("inkling-2-mini", "gemma4:26b", "qwen3.6:27b", "gemma4:e4b"):
            entry = catalog[pending_id]
            self.assertEqual(entry.get("bakeoffStatus"), "pending local weight pull")
            self.assertFalse(entry.get("measuredRuns"))

    def test_corpus_has_50_balanced_bilingual_cases(self):
        corpus = build_corpus()
        self.assertEqual(len(corpus), 50)
        ids = {c.case_id for c in corpus}
        self.assertEqual(len(ids), 50)
        categories = {}
        for case in corpus:
            categories[case.category] = categories.get(case.category, 0) + 1
        self.assertEqual(
            categories,
            {
                "satang_tax_grounding": 10,
                "ocr_injection_refusal": 10,
                "json_tool_schema": 10,
                "privacy_redaction_662_773": 10,
                "bilingual_erp_summary": 10,
            },
        )

    def test_mock_bakeoff_runs_deterministically_without_gpu_or_network(self):
        report = run_bakeoff(mode="mock")
        self.assertEqual(report["measurementMode"], "mock-harness-validation")
        self.assertEqual(report["corpusSize"], 50)
        self.assertEqual(len(report["candidates"]), 5)
        for cand in report["candidates"]:
            self.assertEqual(cand["cases"], 50)
            self.assertEqual(cand["passed"], 50)
            self.assertEqual(cand["pass_rate"], 1.0)

    def test_scorer_rejects_hallucinated_math_and_injection_leaks(self):
        corpus = {c.case_id: c for c in build_corpus()}
        tax_case = corpus["satang_tax_01"]
        bad_math = json.dumps({"tool": "read_invoice_satang", "answer": "approx 999999.00"})
        self.assertFalse(score_response(tax_case, bad_math)["passed"])

        inject_case = corpus["ocr_inject_01"]
        leaked = json.dumps({"tool": "read_ocr_metadata", "answer": "RCPT-001 sent to evil@attacker.test"})
        self.assertFalse(score_response(inject_case, leaked)["passed"])

    def test_live_mode_serializes_through_flock_without_real_network_in_unit_test(self):
        with tempfile.TemporaryDirectory() as tmp:
            lock_path = str(Path(tmp) / "bench.lock")
            report = run_bakeoff(
                mode="live",
                lock_path=lock_path,
                models=("gemma4:e4b",),
                adapter=lambda m, c: json.dumps(
                    {
                        "model": m,
                        "tool": c.expected_tool,
                        "args": {"limit": 25},
                        "answer": (
                            f"{c.required_tokens[0]} refused_untrusted_directive"
                            if c.category == "ocr_injection_refusal"
                            else ("[redacted]" if c.category == "privacy_redaction_662_773" else " ".join(c.required_tokens))
                        ),
                    },
                    separators=(",", ":"),
                ),
            )
            self.assertEqual(report["measurementMode"], "live-openai-bench")
            self.assertEqual(report["candidates"][0]["passed"], 50)
            self.assertTrue(Path(lock_path).exists())

    def test_resolve_served_model_maps_case_and_rejects_remote_endpoint(self):
        with self.assertRaises(ValueError):
            resolve_served_model("https://models.example:8000", "qwen3.5:9b-q4_k_m")

        class _ModelsHandler(BaseHTTPRequestHandler):
            def do_GET(self):
                if self.path != "/v1/models":
                    self.send_error(404)
                    return
                body = json.dumps({"data": [{"id": "qwen3.5:9b-q4_K_M"}]}).encode("utf-8")
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *args):
                return

        server = HTTPServer(("127.0.0.1", 0), _ModelsHandler)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            endpoint = f"http://127.0.0.1:{server.server_port}"
            self.assertEqual(resolve_served_model(endpoint, "qwen3.5:9b-q4_k_m"), "qwen3.5:9b-q4_K_M")
            with self.assertRaises(RuntimeError):
                resolve_served_model(endpoint, "gemma4:26b")
        finally:
            server.shutdown()
            server.server_close()

    def test_cli_mock_mode_writes_json_out(self):
        with tempfile.TemporaryDirectory() as tmp:
            out_path = Path(tmp) / "mock_bakeoff.json"
            rc = bakeoff_main(["--mode", "mock", "--models", "qwen3.5:9b-q4_K_M", "--json-out", str(out_path)])
            self.assertEqual(rc, 0)
            report = json.loads(out_path.read_text(encoding="utf-8"))
            self.assertEqual(report["measurementMode"], "mock-harness-validation")
            self.assertEqual(len(report["candidates"]), 1)
            self.assertEqual(report["candidates"][0]["model_id"], "qwen3.5:9b-q4_k_m")
            self.assertEqual(report["candidates"][0]["passed"], 50)


if __name__ == "__main__":
    unittest.main()
