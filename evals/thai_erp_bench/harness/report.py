import csv
import json
from collections import Counter
from pathlib import Path


def write_reports(records, output_dir):
    path = Path(output_dir)
    path.mkdir(parents=True, exist_ok=False)
    summary = {"run_id": records[0]["run_id"], "bench_version": records[0]["bench_version"],
               "dataset_sha256": records[0]["dataset_sha256"], "items": len(records),
               "execution_errors": sum(record["error"] is not None for record in records),
               "scores": dict(Counter(record["score"]["status"] for record in records))}
    with (path / "records.jsonl").open("w", encoding="utf-8") as stream:
        for record in records:
            stream.write(json.dumps(record, ensure_ascii=False, sort_keys=True, allow_nan=False) + "\n")
    (path / "summary.json").write_text(json.dumps(summary, sort_keys=True, indent=2) + "\n", encoding="utf-8")
    metrics = ["wall_time_s", "prompt_tokens", "completion_tokens", "prefill_tokens_per_s", "decode_tokens_per_s"]
    metadata = ["bench_version", "dataset_sha256", "model", "quant", "context_length", "thinking", "git_commit"]
    fields = ["item_id", "suite", "score", "error"] + metadata + ["sampling", "runtime"] + metrics + ["runtime_peak_rss_bytes"]
    with (path / "summary.csv").open("w", encoding="utf-8", newline="") as stream:
        writer = csv.DictWriter(stream, fieldnames=fields)
        writer.writeheader()
        for record in records:
            row = {"item_id": record["item_id"], "suite": record["suite"], "score": record["score"]["status"],
                   "error": record["error"]["class"] if record["error"] else "",
                   **{key: record[key] for key in metadata},
                   "sampling": json.dumps(record["sampling"], sort_keys=True),
                   "runtime": json.dumps(record["runtime"], sort_keys=True),
                   **{key: record["metrics"][key] for key in metrics},
                   "runtime_peak_rss_bytes": record["metrics"]["memory"]["runtime_peak_rss_bytes"]}
            writer.writerow({key: "'" + value if isinstance(value, str) and value.startswith(("=", "+", "-", "@")) else value
                             for key, value in row.items()})
    lines = ["# Thai ERP benchmark run", "", "Items: {}".format(summary["items"]),
             "Model: " + records[0]["model"], "Thinking mode: " + records[0]["thinking"],
             "Runtime: " + records[0]["runtime"]["name"] + " " + records[0]["runtime"]["version"],
             "Execution errors: {}".format(summary["execution_errors"]),
             "Scores: " + ", ".join("{} {}".format(count, status) for status, count in sorted(summary["scores"].items())),
             "", "See records.jsonl for model, runtime, thinking mode, fingerprint, and per-item metrics.",
             "Blank CSV metrics mean unknown. Null reasons are in records.jsonl.",
             "Pending scores are ungraded. Execution success is not evidence of answer quality.", ""]
    lines += ["| Item | Suite | Score | Wall time (s) | Decode tokens/s | Sampled RSS (bytes) |",
              "| --- | --- | --- | --- | --- | --- |"]
    for record in records:
        values = [record["item_id"], record["suite"], record["score"]["status"],
                  record["metrics"]["wall_time_s"], record["metrics"]["decode_tokens_per_s"],
                  record["metrics"]["memory"]["runtime_peak_rss_bytes"]]
        lines.append("| " + " | ".join("unknown" if value is None else str(value).replace("|", "\\|").replace("\n", " ").replace("\r", " ")
                                        for value in values) + " |")
    (path / "summary.md").write_text("\n".join(lines), encoding="utf-8")
