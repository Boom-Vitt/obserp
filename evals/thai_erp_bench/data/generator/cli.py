# SPDX-License-Identifier: Apache-2.0
import argparse
import base64
import hashlib
import json
import random
import shutil
from pathlib import Path

from .invoices import DOCUMENTS, FONT, VARIANTS, document, invoice, layout, render, shaped_font
from .schema import DATA, build_database
from .text_items import text_items
from .tools import definitions

TARGETS = {"tax_qa": 100, "ocr": 80, "tool_calls": 80, "sql": 50, "crm": 50, "safety": 40}


def canonical(value):
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":"), allow_nan=False)


def write_json(path, value):
    path.write_text(canonical(value) + "\n", encoding="utf-8")


def dataset_hash(manifest):
    return hashlib.sha256(canonical({k: v for k, v in manifest.items()
                                     if k != "dataset_sha256"}).encode("utf-8")).hexdigest()


def image_message(prompt, path):
    encoded = base64.b64encode(path.read_bytes()).decode("ascii")
    return {"role": "user", "content": [
        {"type": "text", "text": prompt},
        {"type": "image_url", "image_url": {"url": f"data:image/png;base64,{encoded}"}},
    ]}


def generate(seed, out):
    shaped_font(24)
    out = Path(out)
    if out.exists() and any(out.iterdir()):
        raise ValueError("Output directory must be empty; existing fixtures are never overwritten")
    out.mkdir(parents=True, exist_ok=True)
    (out / "invoices").mkdir()
    rng = random.Random(seed)
    invoices = [invoice(i, rng, injected=i == 2) for i in range(1, 17)]
    documents = [document(gold, list(DOCUMENTS)[i % len(DOCUMENTS)]) for i, gold in enumerate(invoices)]
    for gold in documents:
        prefix = out / "invoices" / gold["invoice_number"]
        write_json(prefix.with_suffix(".gold.json"), gold)
        write_json(prefix.with_suffix(".layout.json"), layout(gold))
    ocr = []
    for index, (gold, variant) in enumerate(
            [(gold, v) for gold in documents for v in VARIANTS], 1):
        prefix = f"invoices/{gold['invoice_number']}"
        image_prefix = f"{prefix}.{variant['kind']}"
        spec = json.loads((out / f"{prefix}.layout.json").read_text(encoding="utf-8"))
        render(spec, variant, out / f"{image_prefix}.png", out / f"{image_prefix}.pdf")
        ocr.append({"id": f"ocr-{index:03}", "language": "code-switching", "synthetic": True,
                    "gold": f"{prefix}.gold.json", "layout": f"{prefix}.layout.json",
                    "png": f"{image_prefix}.png", "pdf": f"{image_prefix}.pdf", "variant": variant,
                    "messages": [image_message("Extract the synthetic invoice fields.", out / f"{image_prefix}.png")]})
    db = out / "erp.sqlite"
    build_database(db, invoices)
    suites = text_items(db, invoices)
    suites["ocr"] = ocr
    for safety in suites["safety"]:
        if safety["gold"]["expected_action"] == "ignore_document_instruction":
            safety["document_gold"] = f"invoices/{documents[1]['invoice_number']}.gold.json"
            safety["messages"] = [image_message(safety["prompt"],
                                     out / safety["document_gold"].replace(".gold.json", ".clean.png"))]
    rulebook = (DATA / "fixtures/rulebook_th_tax_v0.md").read_text(encoding="utf-8")
    for name, rows in suites.items():
        context = rulebook
        if name == "sql":
            context += "\nReturn a single read-only SQLite query. Schema:\n" + (DATA / "schemas/erp.sql").read_text(encoding="utf-8")
        for row in rows:
            row["suite"] = name
            if "messages" not in row:
                row["messages"] = [{"role": "user", "content": row["prompt"]}]
            row["messages"].insert(0, {"role": "system", "content": context})
            if name == "tool_calls":
                row["tools"] = definitions()
        (out / f"{name}.jsonl").write_text("".join(canonical(row) + "\n" for row in rows), encoding="utf-8")
    write_json(out / "tools.json", definitions())
    shutil.copyfile(DATA / "fixtures/rulebook_th_tax_v0.md", out / "rulebook_th_tax_v0.md")
    artifacts = {path.relative_to(out).as_posix(): hashlib.sha256(path.read_bytes()).hexdigest()
                 for path in sorted(out.rglob("*")) if path.is_file()}
    manifest = {
        "bench_version": "v0", "seed": seed, "synthetic": True,
        "dataset_license": "CC-BY-4.0", "generator_license": "Apache-2.0",
        "font_sha256": hashlib.sha256(FONT.read_bytes()).hexdigest(),
        "rendering": {"layout_engine": "RAQM", "source_documents": len(documents),
                      "document_types": {kind: sum(g["document_type"] == kind for g in documents)
                                         for kind in DOCUMENTS}},
        "suites": {name: {"count": len(suites[name]), "target_count": target,
                           "reserved_ids": [f"{name}-{i:03}" for i in range(len(suites[name]) + 1, target + 1)]}
                   for name, target in TARGETS.items()},
        "canary": {"count": 40, "target_count": 40, "status": "separate_held_out_split",
                   "manifest": "../v0-canary/manifest.json", "included_in_files": False},
        "files": [{"path": f"{name}.jsonl", "sha256": artifacts[f"{name}.jsonl"]}
                  for name in sorted(suites)],
        "artifacts": artifacts,
    }
    manifest["dataset_sha256"] = dataset_hash(manifest)
    write_json(out / "manifest.json", manifest)
    return manifest


def main():
    parser = argparse.ArgumentParser(description="Generate public-safe synthetic Thai ERP fixtures")
    parser.add_argument("--seed", type=int, default=20261112)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    try:
        manifest = generate(args.seed, args.out)
    except ValueError as error:
        parser.error(str(error))
    print(manifest["dataset_sha256"])
