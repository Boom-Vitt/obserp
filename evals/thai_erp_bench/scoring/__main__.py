"""Rescore saved messages without contacting an inference server."""
import argparse
from copy import deepcopy
import json
from pathlib import Path
import sys

from ..harness.runner import canonical, read_json
from . import Scorer
from .aggregate import CONFIG, summarize


def score_records(scorer, records):
    groups = {}
    for record in records:
        if record["item_id"] not in scorer.items or record["dataset_sha256"] != scorer.dataset_sha256:
            raise ValueError("record does not belong to this fixture pack")
        item = scorer.items[record["item_id"]]
        if record["suite"] != item["suite"] or record["bench_version"] != scorer.version:
            raise ValueError("record fixture metadata mismatch")
        key = canonical({field: record[field] for field in CONFIG})
        group = groups.setdefault(key, {})
        if record["item_id"] in group:
            raise ValueError("duplicate item in configuration")
        group[record["item_id"]] = record
    if not groups:
        raise ValueError("no saved records")
    scored = []
    for key, group in sorted(groups.items()):
        config = json.loads(key)
        for item_id, item in sorted(scorer.items.items()):
            record = deepcopy(group.get(item_id, {**config, "item_id": item_id, "suite": item["suite"], "output": None}))
            human_ratings = record.get("score", {}).get("human_ratings")
            record["score"] = scorer(item, None if record.get("error") else record.get("output"))
            if human_ratings is not None:
                record["score"]["human_ratings"] = human_ratings
            scored.append(record)
    return scored


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--manifest", type=Path, required=True)
    parser.add_argument("--records", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True, help="new output directory")
    args = parser.parse_args(argv)
    try:
        if args.out.exists():
            raise ValueError("output already exists")
        scorer = Scorer(args.manifest)
        records = [read_json(line) for line in args.records.read_text(encoding="utf-8").splitlines() if line.strip()]
        scored = score_records(scorer, records)
        summary = summarize(scored)
        args.out.mkdir(parents=True, exist_ok=False)
        (args.out / "records.jsonl").write_bytes(b"".join(canonical(record) + b"\n" for record in scored))
        (args.out / "summary.json").write_bytes(canonical(summary) + b"\n")
        print("Scored {} items in {} configuration groups.".format(len(scored), len(summary["groups"])))
        return 1 if any(not g["headline_allowed"] for g in summary["groups"]) else 0
    except (OSError, ValueError, TypeError, KeyError):
        print("Scoring input error. Check fixture hashes, record metadata, and output directory.", file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
