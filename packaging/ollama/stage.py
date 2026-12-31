#!/usr/bin/env python3
"""Copy an extracted Ollama archive into the bundle tree.

The caller verifies the archive checksum before extraction. Unused GPU/quantizer
artifacts (`cuda_*`, `rocm*`, `llama-quantize`) are always omitted, and when
`--target darwin-arm64` is passed, foreign `x86_64`-only Mach-O runners/dylibs,
universal `x86_64` executable slices (`lipo -thin arm64`), and (with
`--prune-mlx`) redundant `mlx_metal_*` runtimes are stripped to cut installer
and runtime weight by ~445 MB while keeping `RUNTIME_NOTICES.json` byte-exact.
"""

import argparse
import hashlib
import json
import os
import re
import shutil
import struct
import subprocess
import sys

MH_MAGIC = 0xFEEDFACE
MH_CIGAM = 0xCEFAEDFE
MH_MAGIC_64 = 0xFEEDFACF
MH_CIGAM_64 = 0xCFFAEDFE
FAT_MAGIC = 0xCAFEBABE
FAT_CIGAM = 0xBEBAFECA
FAT_MAGIC_64 = 0xCAFEBABF
FAT_CIGAM_64 = 0xBFBAFECA

CPU_TYPE_NAMES = {
    0x01000007: "x86_64",
    0x0100000C: "arm64",
    0x0200000C: "arm64_32",
    0x00000007: "i386",
}


def macho_archs(path):
    """Return the set of Mach-O CPU architectures in a regular file, or empty."""
    if os.path.islink(path) or not os.path.isfile(path):
        return set()
    try:
        with open(path, "rb") as f:
            head = f.read(4096)
    except OSError:
        return set()
    if len(head) < 8:
        return set()
    be_magic = struct.unpack_from(">I", head, 0)[0]
    if be_magic in (FAT_MAGIC, FAT_MAGIC_64):
        nfat = struct.unpack_from(">I", head, 4)[0]
        stride = 32 if be_magic == FAT_MAGIC_64 else 20
        if 1 <= nfat <= 16 and len(head) >= 8 + nfat * stride:
            archs = set()
            for i in range(nfat):
                cputype = struct.unpack_from(">I", head, 8 + i * stride)[0]
                archs.add(CPU_TYPE_NAMES.get(cputype, hex(cputype)))
            return archs
        return set()
    le_magic = struct.unpack_from("<I", head, 0)[0]
    if le_magic in (MH_MAGIC, MH_MAGIC_64):
        cputype = struct.unpack_from("<I", head, 4)[0]
        return {CPU_TYPE_NAMES.get(cputype, hex(cputype))}
    if be_magic in (MH_MAGIC, MH_MAGIC_64):
        cputype = struct.unpack_from(">I", head, 4)[0]
        return {CPU_TYPE_NAMES.get(cputype, hex(cputype))}
    return set()


def find_binary(root):
    matches = []
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = [name for name in dirnames if name != "__MACOSX" and not name.startswith("._")]
        for name in filenames:
            if name in ("ollama", "ollama.exe") and not name.startswith("._"):
                matches.append(os.path.join(dirpath, name))
    if not matches:
        raise SystemExit("ollama binary missing in archive")

    def rank(path):
        parent = os.path.basename(os.path.dirname(path))
        score = 0
        if parent == "bin":
            score += 100
        if os.path.basename(path) == "ollama.exe":
            score += 10
        score -= path.count(os.sep)
        return score

    matches.sort(key=rank, reverse=True)
    return matches[0]


def tree_root(binary):
    parent = os.path.dirname(binary)
    if os.path.basename(parent) == "bin":
        return os.path.dirname(parent)
    return parent


def _prune_darwin_arm64(dest, omitted):
    """Remove x86_64-only Mach-O shared libraries, broken symlinks, and thin universal binaries."""
    for dirpath, _dirnames, filenames in os.walk(dest):
        for name in sorted(filenames):
            path = os.path.join(dirpath, name)
            if os.path.islink(path):
                continue
            if not (name.endswith(".so") or name.endswith(".dylib")):
                continue
            archs = macho_archs(path)
            if archs == {"x86_64"}:
                os.unlink(path)
                omitted.add("x86_64_macho")

    # Remove symlinks left dangling after pruning x86_64 libraries.
    removed = True
    while removed:
        removed = False
        for dirpath, _dirnames, filenames in os.walk(dest):
            for name in filenames:
                path = os.path.join(dirpath, name)
                if os.path.islink(path) and not os.path.exists(path):
                    os.unlink(path)
                    removed = True

    lipo_bin = shutil.which("lipo") if sys.platform == "darwin" else None
    if not lipo_bin:
        return
    for dirpath, _dirnames, filenames in os.walk(dest):
        for name in sorted(filenames):
            path = os.path.join(dirpath, name)
            if os.path.islink(path) or not os.path.isfile(path):
                continue
            archs = macho_archs(path)
            if "x86_64" in archs and "arm64" in archs:
                mode = os.stat(path).st_mode
                tmp_out = path + ".arm64.tmp"
                try:
                    subprocess.run(
                        [lipo_bin, path, "-thin", "arm64", "-output", tmp_out],
                        check=True,
                        stdout=subprocess.PIPE,
                        stderr=subprocess.PIPE,
                    )
                    os.chmod(tmp_out, mode)
                    os.replace(tmp_out, path)
                    omitted.add("x86_64_slices")
                finally:
                    if os.path.exists(tmp_out):
                        os.unlink(tmp_out)


def write_notice_inventory(root):
    """Bind all original runtime notices, including incorporated native code."""
    required = {
        "GO_LICENSE", "LLAMA_CPP_LICENSE", "LLAMA_CPP_VENDORS_LICENSE",
        "CPP_HTTPLIB_LICENSE",
    }
    # FMT and PICOJSON are the notices of the MLX and xgrammar components in the macOS and Linux archives. The pinned
    # Windows archive carries neither component (CPU, Vulkan and CUDA ggml runners plus llama-server) and ships exactly
    # the four notices above, so they are required everywhere else and inventoried wherever they are present.
    if not os.path.isfile(os.path.join(root, "ollama.exe")):
        required.update({"FMT_LICENSE", "PICOJSON_LICENSE"})
    names = set()
    notices = []
    inspected = 0
    total = 0
    pattern = re.compile(r"(?:^|[._-])(?:licen[cs]es?|notices?|copying|copyright)(?:[._-]|$)", re.I)
    for directory, directories, files in os.walk(root):
        directories.sort()
        for name in sorted(files):
            inspected += 1
            if inspected > 100000:
                raise SystemExit("Ollama runtime notice traversal exceeded 100000 files")
            if name == "RUNTIME_NOTICES.json":
                continue
            names.add(name)
            if not pattern.search(name):
                continue
            path = os.path.join(directory, name)
            if os.path.commonpath([os.path.realpath(root), os.path.realpath(path)]) != os.path.realpath(root):
                raise SystemExit("Ollama notice symlink escapes staged runtime: " + name)
            size = os.path.getsize(path)
            total += size
            if size <= 0 or size > 4 * 1024 * 1024 or total > 16 * 1024 * 1024:
                raise SystemExit("empty or oversized original Ollama notice: " + name)
            with open(path, "rb") as source:
                digest = hashlib.sha256(source.read()).hexdigest()
            notices.append({"path": os.path.relpath(path, root).replace(os.sep, "/"), "sha256": digest, "bytes": size})
    if any("mlx" in name.lower() and not pattern.search(name) for name in names):
        required.update({"MLX_LICENSE", "MLX_C_LICENSE", "DLPACK_LICENSE"})
    if any("xgrammar" in name.lower() and not pattern.search(name) for name in names):
        required.update({"XGRAMMAR_LICENSE", "XGRAMMAR_NOTICE"})
    # Linux archives keep these under lib/ollama/, macOS/Windows at the root: match
    # by file name, then bind the exact relative path of each original notice.
    by_name = {}
    for notice in notices:
        by_name.setdefault(os.path.basename(notice["path"]), []).append(notice["path"])
    missing = sorted(name for name in required if name not in by_name)
    if missing:
        raise SystemExit("Ollama incorporated-code full notices missing: " + ", ".join(missing))
    ambiguous = sorted(name for name in required if len(by_name[name]) != 1)
    if ambiguous:
        raise SystemExit("Ollama incorporated-code notices are ambiguous: " + ", ".join(ambiguous))
    required = {by_name[name][0] for name in required}
    inventory = {
        "format": 1,
        "scope": "Original full notice files copied with the actual Ollama runtime; archive/source provenance remains separate, not inferred from SPDX.",
        "required": sorted(required),
        "files": sorted(notices, key=lambda entry: entry["path"]),
    }
    with open(os.path.join(root, "RUNTIME_NOTICES.json"), "w", encoding="utf-8", newline="\n") as destination:
        json.dump(inventory, destination, ensure_ascii=False, indent=2)
        destination.write("\n")
    print("notice_files=" + str(len(notices)))


def parse_args(argv):
    parser = argparse.ArgumentParser(
        prog="stage.py",
        usage="%(prog)s [--target {darwin-arm64,linux-x64,win32-x64}] [--prune-mlx] EXTRACTED_ROOT DEST ORIGINAL_OLLAMA_LICENSE",
    )
    parser.add_argument("--target", choices=["darwin-arm64", "linux-x64", "win32-x64"], default=None)
    parser.add_argument("--prune-mlx", action="store_true")
    parser.add_argument("extracted_root")
    parser.add_argument("dest")
    parser.add_argument("license_source")
    return parser.parse_args(argv)


def main(argv=None):
    args = parse_args(sys.argv[1:] if argv is None else argv)
    src = os.path.abspath(args.extracted_root)
    dest = os.path.abspath(args.dest)
    license_source = os.path.abspath(args.license_source)
    if not os.path.isfile(license_source) or os.path.getsize(license_source) == 0:
        raise SystemExit("original full Ollama license missing")
    binary = find_binary(src)
    root = tree_root(binary)
    omitted = set()

    def ignore(directory, names):
        skip = []
        for name in names:
            full = os.path.join(directory, name)
            if name.startswith("._") or name == "__MACOSX":
                skip.append(name)
            elif name.startswith("cuda_") or name.startswith("rocm"):
                skip.append(name)
                omitted.add(name)
            elif name in ("llama-quantize", "llama-quantize.exe") or name.startswith("libllama-quantize-impl."):
                skip.append(name)
                omitted.add("llama-quantize")
            elif args.prune_mlx and name.startswith("mlx_metal_") and os.path.isdir(full):
                skip.append(name)
                omitted.add(name)
        return skip

    if os.path.exists(dest):
        shutil.rmtree(dest)
    shutil.copytree(root, dest, symlinks=True, ignore=ignore)
    staged = find_binary(dest)
    if os.path.isfile(staged):
        mode = os.stat(staged).st_mode
        os.chmod(staged, mode | 0o755)
    for dirpath, dirnames, filenames in os.walk(dest):
        for name in dirnames:
            if name.startswith("cuda_") or name.startswith("rocm"):
                raise SystemExit("gpu runner was copied: " + name)
            if args.prune_mlx and name.startswith("mlx_metal_"):
                raise SystemExit("mlx runtime was copied: " + name)
        for name in filenames:
            if name in ("llama-quantize", "llama-quantize.exe") or name.startswith("libllama-quantize-impl."):
                raise SystemExit("quantizer binary was copied: " + name)
    if args.target == "darwin-arm64":
        _prune_darwin_arm64(dest, omitted)
    shutil.copyfile(license_source, os.path.join(dest, "OLLAMA_LICENSE.txt"))
    write_notice_inventory(dest)
    total_bytes = sum(
        os.path.getsize(os.path.join(dp, fn))
        for dp, _, fns in os.walk(dest)
        for fn in fns
        if not os.path.islink(os.path.join(dp, fn))
    )
    if omitted:
        print("omitted=" + ",".join(sorted(omitted)))
    else:
        print("omitted=none")
    print("total_bytes=" + str(total_bytes))
    print("binary=" + staged)


if __name__ == "__main__":
    main()
