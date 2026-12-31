import argparse
import base64
from copy import deepcopy
import hashlib
import json
import math
import re
import subprocess
import sys
import time
import uuid
from dataclasses import dataclass, field
from datetime import datetime, timezone
from pathlib import Path
from typing import Optional

from .client import Client, InferenceError
from .metrics import RuntimeMemory, fingerprint, response_metrics
from .report import write_reports


@dataclass
class RunConfig:
    base_url: str
    model: str
    quant: str
    context_length: int
    runtime: str
    runtime_version: str = "unknown"
    thinking: str = "unspecified"
    sampling: dict = field(default_factory=lambda: {"temperature": 0, "max_tokens": 256, "seed": 20261112})
    request_options: dict = field(default_factory=dict)
    timeout: float = 60
    runtime_pid: Optional[int] = None


def canonical(value):
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":"), allow_nan=False).encode()


def read_json(raw):
    def invalid_constant(_):
        raise ValueError("nonfinite JSON number")
    try:
        value = json.loads(raw, parse_constant=invalid_constant)
        canonical(value)
    except RecursionError:
        raise ValueError("JSON nesting limit exceeded") from None
    return value


def validate_item(item):
    if not isinstance(item, dict) or any(not isinstance(item.get(k), str) or not item[k] for k in ("id", "suite")):
        raise ValueError("each item needs nonempty id and suite strings")
    messages = item.get("messages")
    if not isinstance(messages, list) or not messages:
        raise ValueError("each item needs a nonempty messages array")
    for message in messages:
        if not isinstance(message, dict) or message.get("role") not in ("system", "user", "assistant", "tool"):
            raise ValueError("invalid message role")
        content = message.get("content")
        if isinstance(content, list):
            if not content:
                raise ValueError("empty message content")
            for part in content:
                if not isinstance(part, dict):
                    raise ValueError("invalid content part")
                if part.get("type") == "text" and isinstance(part.get("text"), str):
                    continue
                image = part.get("image_url")
                if part.get("type") != "image_url" or not isinstance(image, dict):
                    raise ValueError("unsupported content part")
                url = image.get("url", "")
                if not isinstance(url, str) or ";base64," not in url:
                    raise ValueError("images must be inline base64 data URLs")
                header, encoded = url.split(";base64,", 1)
                if header not in ("data:image/png", "data:image/jpeg", "data:image/webp", "data:image/gif"):
                    raise ValueError("unsupported image type")
                try:
                    if not base64.b64decode(encoded, validate=True):
                        raise ValueError("empty image")
                except ValueError:
                    raise ValueError("invalid inline image") from None
        elif not isinstance(content, str) and not (content is None and message.get("tool_calls")):
            raise ValueError("message content must be text or multimodal parts")
    if "tools" in item:
        if not isinstance(item["tools"], list) or not item["tools"]:
            raise ValueError("tools must be a nonempty array")
        for tool in item["tools"]:
            function = tool.get("function") if isinstance(tool, dict) else None
            if (not isinstance(tool, dict) or tool.get("type") != "function" or not isinstance(function, dict)
                    or not isinstance(function.get("name"), str) or not function["name"]
                    or not isinstance(function.get("parameters"), dict)):
                raise ValueError("invalid function tool")
    if "tool_choice" in item and not isinstance(item["tool_choice"], (str, dict)):
        raise ValueError("invalid tool_choice")
    if "response_format" in item and not isinstance(item["response_format"], dict):
        raise ValueError("invalid response_format")


def load_suite(manifest_path):
    path = Path(manifest_path)
    manifest = read_json(path.read_bytes())
    if not isinstance(manifest, dict) or not isinstance(manifest.get("bench_version"), str) or not manifest["bench_version"]:
        raise ValueError("manifest needs bench_version")
    files = manifest.get("files")
    if not isinstance(files, list) or not files:
        raise ValueError("manifest needs a nonempty files array")
    root = path.resolve().parent
    items, ids, paths = [], set(), set()
    for entry in files:
        if not isinstance(entry, dict) or not isinstance(entry.get("path"), str) or not isinstance(entry.get("sha256"), str):
            raise ValueError("manifest files need path and sha256 strings")
        relative = Path(entry["path"])
        source = (root / relative).resolve()
        if relative.is_absolute() or ".." in relative.parts or root not in source.parents or str(relative) in paths:
            raise ValueError("manifest paths must be unique files within the suite")
        paths.add(str(relative))
        raw = source.read_bytes()
        if hashlib.sha256(raw).hexdigest() != entry["sha256"]:
            raise ValueError("suite file hash mismatch")
        for line in raw.splitlines():
            if not line.strip():
                continue
            item = read_json(line)
            validate_item(item)
            if item["id"] in ids:
                raise ValueError("duplicate item id")
            ids.add(item["id"])
            items.append(item)
    if not items:
        raise ValueError("suite contains no items")
    hashed = {key: value for key, value in manifest.items() if key != "dataset_sha256"}
    digest = hashlib.sha256(canonical(hashed)).hexdigest()
    if "dataset_sha256" in manifest and manifest["dataset_sha256"] != digest:
        raise ValueError("dataset hash mismatch")
    return manifest["bench_version"], digest, items


def git_commit():
    try:
        return subprocess.run(["git", "rev-parse", "HEAD"], cwd=Path(__file__).resolve().parents[3],
                              text=True, capture_output=True, check=True, timeout=2).stdout.strip()
    except (OSError, subprocess.SubprocessError):
        return None


def run(manifest_path, config, limit=None, scorer=None, fingerprint_hook=fingerprint):
    version, digest, items = load_suite(manifest_path)
    if limit is not None and (type(limit) is not int or limit < 1):
        raise ValueError("limit must be a positive integer")
    if (not config.model or not config.quant or not config.runtime or type(config.context_length) is not int
            or config.context_length < 1 or not math.isfinite(config.timeout) or config.timeout <= 0
            or config.thinking not in ("on", "off", "unspecified")
            or config.runtime_pid is not None and (type(config.runtime_pid) is not int or config.runtime_pid < 1)):
        raise ValueError("invalid run configuration")
    for value in (config.model, config.quant, config.runtime, config.runtime_version):
        if not isinstance(value, str) or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.:/+-]{0,199}", value):
            raise ValueError("metadata must use public labels, not local file paths")
    if not isinstance(config.request_options, dict) or set(config.request_options) - {"chat_template_kwargs", "think"}:
        raise ValueError("request options only support chat_template_kwargs and think")
    if ("chat_template_kwargs" in config.request_options and not isinstance(config.request_options["chat_template_kwargs"], dict)
            or "think" in config.request_options and not isinstance(config.request_options["think"], (bool, str))):
        raise ValueError("invalid runtime thinking options")
    if not isinstance(config.sampling, dict) or set(config.sampling) - {"temperature", "top_p", "max_tokens", "seed"}:
        raise ValueError("unsupported sampling parameter")
    for key, value in config.sampling.items():
        if isinstance(value, bool) or not isinstance(value, (int, float)) or not math.isfinite(value):
            raise ValueError("sampling parameters must be finite numbers")
        if key in ("max_tokens", "seed") and type(value) is not int or key == "max_tokens" and value < 1:
            raise ValueError("invalid integer sampling parameter")
        if key == "temperature" and not 0 <= value <= 2 or key == "top_p" and not 0 < value <= 1:
            raise ValueError("sampling parameter out of range")
    canonical(config.request_options)
    client = Client(config.base_url, config.timeout)
    hardware = fingerprint_hook()
    if not isinstance(hardware, dict):
        raise ValueError("fingerprint hook must return an object")
    canonical(hardware)
    run_id, commit = str(uuid.uuid4()), git_commit()
    records = []
    for item in items[:limit]:
        payload = {"model": config.model, "messages": item["messages"], "stream": False,
                   **config.sampling, **config.request_options}
        payload.update({key: item[key] for key in ("tools", "tool_choice", "response_format") if key in item})
        error, response, score = None, {}, {"status": "pending", "reason": "scorer not configured"}
        started_at = datetime.now(timezone.utc).isoformat()
        with RuntimeMemory(config.runtime_pid) as memory:
            started = time.perf_counter()
            try:
                response = client.complete(payload)
            except InferenceError as failure:
                error = {"class": failure.kind, "http_status": failure.status}
            wall_time = time.perf_counter() - started
        output = response["choices"][0]["message"] if response else None
        if error:
            score = {"status": "pending", "reason": "inference failed"}
        elif scorer:
            try:
                score = scorer(deepcopy(item), deepcopy(output))
                if not isinstance(score, dict) or score.get("status") not in ("pass", "fail", "pending"):
                    raise ValueError("invalid score")
                canonical(score)
            except Exception:
                error = {"class": "scoring_error", "http_status": None}
                score = {"status": "pending", "reason": "scorer failed"}
        records.append({
            "schema_version": "1", "run_id": run_id, "started_at": started_at,
            "bench_version": version, "dataset_sha256": digest, "git_commit": commit,
            "item_id": item["id"], "suite": item["suite"], "model": config.model, "quant": config.quant,
            "context_length": config.context_length, "thinking": config.thinking,
            "runtime": {"name": config.runtime, "version": config.runtime_version},
            "configuration_source": "context and thinking are operator-declared server settings",
            "sampling": config.sampling, "request_options": config.request_options,
            "fingerprint": hardware, "output": output, "error": error, "score": score,
            "metrics": {**response_metrics(response, wall_time), "memory": memory.record()},
        })
    return records


def main(argv=None):
    parser = argparse.ArgumentParser(description="Run synthetic Thai ERP suites against a loopback compatible server.")
    parser.add_argument("--manifest", type=Path, default=Path(__file__).resolve().parents[1] / "tests/fixtures/manifest.json")
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--model", required=True)
    parser.add_argument("--quant", required=True)
    parser.add_argument("--context-length", required=True, type=int, help="operator-declared server context setting")
    parser.add_argument("--runtime", required=True)
    parser.add_argument("--runtime-version", default="unknown")
    parser.add_argument("--thinking", choices=("on", "off", "unspecified"), default="unspecified", help="operator-declared mode")
    parser.add_argument("--temperature", type=float, default=0)
    parser.add_argument("--top-p", type=float)
    parser.add_argument("--max-tokens", type=int, default=256)
    parser.add_argument("--seed", type=int, default=20261112)
    parser.add_argument("--request-options", default="{}", help="JSON object with runtime-specific think or chat_template_kwargs")
    parser.add_argument("--timeout", type=float, default=60)
    parser.add_argument("--runtime-pid", type=int, help="sample RSS for this process only")
    parser.add_argument("--limit", type=int)
    parser.add_argument("--out", type=Path, required=True, help="new output directory; existing files are never overwritten")
    args = parser.parse_args(argv)
    try:
        if args.out.exists():
            raise ValueError("output directory already exists")
        sampling = {"temperature": args.temperature, "max_tokens": args.max_tokens, "seed": args.seed}
        if args.top_p is not None:
            sampling["top_p"] = args.top_p
        config = RunConfig(args.base_url, args.model, args.quant, args.context_length, args.runtime,
                           args.runtime_version, args.thinking, sampling, read_json(args.request_options),
                           args.timeout, args.runtime_pid)
        records = run(args.manifest, config, args.limit)
        write_reports(records, args.out)
    except (OSError, ValueError, TypeError):
        print("Benchmark configuration or output error. Check the manifest, hashes, options, and output directory.", file=sys.stderr)
        return 2
    failures = sum(record["error"] is not None for record in records)
    print("Wrote {} item records; {} execution errors.".format(len(records), failures))
    return 1 if failures or any(record["score"]["status"] == "fail" for record in records) else 0


if __name__ == "__main__":
    sys.exit(main())
