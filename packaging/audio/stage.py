#!/usr/bin/env python3
"""Verify and stage pinned local ASR/TTS audio runtime artifacts and notices."""

from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import stat
import sys


MANIFEST_PATH = Path(__file__).resolve().parent / "manifest.json"


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        while chunk := f.read(65536):
            h.update(chunk)
    return h.hexdigest()


def load_manifest(path: Path = MANIFEST_PATH) -> dict:
    data = json.loads(path.read_text(encoding="utf-8"))
    if data.get("format") != 1:
        raise ValueError("unsupported audio manifest format")
    components = data.get("components")
    if not isinstance(components, list) or not components:
        raise ValueError("audio manifest must declare components")
    seen_ids = set()
    for comp in components:
        cid = comp.get("id", "")
        if not cid or cid in seen_ids:
            raise ValueError(f"invalid duplicate component id: {cid!r}")
        if not comp.get("license") or not comp.get("upstream") or not comp.get("version"):
            raise ValueError(f"incomplete metadata for {cid}")
        seen_ids.add(cid)
    return data


def verify_and_emit_notices(audio_dir: Path, expected_sha256: dict[str, str], manifest: dict | None = None) -> dict:
    if manifest is None:
        manifest = load_manifest()
    if not audio_dir.is_dir():
        raise FileNotFoundError(f"audio directory missing: {audio_dir}")
    recorded_files = []
    for rel, want_digest in sorted(expected_sha256.items()):
        target = audio_dir / rel
        st = os.lstat(target)
        if stat.S_ISLNK(st.st_mode) or not stat.S_ISREG(st.st_mode):
            raise ValueError(f"audio asset must be a regular file (no symlinks): {target}")
        actual = sha256_file(target)
        if actual != want_digest.lower():
            raise ValueError(f"sha256 mismatch for {rel}: got {actual}, want {want_digest}")
        recorded_files.append({"path": rel, "bytes": st.st_size, "sha256": actual})

    notices = {
        "format": 1,
        "components": manifest["components"],
        "files": recorded_files,
    }
    (audio_dir / "AUDIO_NOTICES.json").write_text(
        json.dumps(notices, indent=2) + "\n", encoding="utf-8"
    )
    return notices


def main(argv: list[str]) -> int:
    manifest = load_manifest()
    if "--check-manifest" in argv:
        print(f"audio manifest ok ({len(manifest['components'])} components)")
        return 0
    print("usage: stage.py --check-manifest", file=sys.stderr)
    return 2


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
