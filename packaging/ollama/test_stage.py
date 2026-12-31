import json
import os
import pathlib
import struct
import subprocess
import tempfile
import unittest
from unittest import mock

import stage

REPO = pathlib.Path(__file__).resolve().parents[2]
LICENSE_SRC = REPO / "packaging" / "ollama" / "OLLAMA_LICENSE.txt"
NOTICE_FILES = [
    "GO_LICENSE",
    "LLAMA_CPP_LICENSE",
    "LLAMA_CPP_VENDORS_LICENSE",
    "CPP_HTTPLIB_LICENSE",
    "FMT_LICENSE",
    "PICOJSON_LICENSE",
]


def macho_header(cputype: int, size: int = 64) -> bytes:
    return struct.pack("<II", stage.MH_MAGIC_64, cputype) + b"\x00" * (size - 8)


def fat_header(cputypes: list[int]) -> bytes:
    body = bytearray(struct.pack(">II", stage.FAT_MAGIC, len(cputypes)))
    offset = 4096
    for cputype in cputypes:
        body.extend(struct.pack(">IIIII", cputype, 0, offset, 64, 14))
        offset += 64
    return bytes(body)


def audit_ollama_with_node(staged: pathlib.Path) -> None:
    cmd = [
        "node",
        "--input-type=module",
        "-e",
        (
            "import { auditOllamaNotices } from './packaging/collect-notices.mjs';"
            "auditOllamaNotices(process.argv[1]);"
        ),
        str(staged),
    ]
    res = subprocess.run(cmd, cwd=REPO, capture_output=True, text=True, check=False)
    if res.returncode != 0:
        raise AssertionError(f"auditOllamaNotices failed:\n{res.stdout}\n{res.stderr}")


class StageOllamaTest(unittest.TestCase):
    def _seed_notices(self, root: pathlib.Path, windows: bool = False) -> None:
        files = NOTICE_FILES[:4] if windows else NOTICE_FILES
        for name in files:
            (root / name).write_text(f"notice text for {name}\n", encoding="utf-8")

    def test_darwin_arm64_prunes_x86_64_dylibs_quantize_and_mlx(self):
        with tempfile.TemporaryDirectory() as tmpdir:
            tmp = pathlib.Path(tmpdir)
            src = tmp / "src"
            dest = tmp / "out"
            src.mkdir()
            self._seed_notices(src)
            (src / "ollama").write_bytes(macho_header(0x0100000C, 128))
            (src / "llama-server").write_bytes(macho_header(0x0100000C, 128))
            (src / "llama-quantize").write_bytes(macho_header(0x0100000C, 128))
            (src / "libllama-quantize-impl.dylib").write_bytes(macho_header(0x01000007, 128))
            (src / "libggml-cpu-haswell.so").write_bytes(macho_header(0x01000007, 128))
            (src / "libggml-base.0.27.0.dylib").write_bytes(macho_header(0x01000007, 128))
            os.symlink("libggml-base.0.27.0.dylib", src / "libggml-base.0.dylib")
            os.symlink("libggml-base.0.dylib", src / "libggml-base.dylib")
            (src / "libarm64-keep.dylib").write_bytes(macho_header(0x0100000C, 128))
            for mlx_dir in ("mlx_metal_v3", "mlx_metal_v4"):
                d = src / mlx_dir
                d.mkdir()
                (d / "libmlx.dylib").write_bytes(macho_header(0x0100000C, 256))
                (d / "mlx.metallib").write_bytes(b"metallib")

            res = subprocess.run(
                ["python3", str(REPO / "packaging/ollama/stage.py"), "--target", "darwin-arm64", "--prune-mlx", str(src), str(dest), str(LICENSE_SRC)],
                capture_output=True,
                text=True,
                check=True,
            )
            self.assertIn("omitted=llama-quantize,mlx_metal_v3,mlx_metal_v4,x86_64_macho", res.stdout)
            self.assertFalse((dest / "mlx_metal_v3").exists())
            self.assertFalse((dest / "mlx_metal_v4").exists())
            self.assertFalse((dest / "llama-quantize").exists())
            self.assertFalse((dest / "libllama-quantize-impl.dylib").exists())
            self.assertFalse((dest / "libggml-cpu-haswell.so").exists())
            self.assertFalse((dest / "libggml-base.0.27.0.dylib").exists())
            self.assertFalse((dest / "libggml-base.0.dylib").is_symlink())
            self.assertFalse((dest / "libggml-base.dylib").is_symlink())
            self.assertTrue((dest / "libarm64-keep.dylib").exists())
            self.assertTrue((dest / "RUNTIME_NOTICES.json").is_file())
            audit_ollama_with_node(dest)

    def test_darwin_arm64_lipo_thin_invoked_on_universal_binary(self):
        with tempfile.TemporaryDirectory() as tmpdir:
            tmp = pathlib.Path(tmpdir)
            src = tmp / "src"
            dest = tmp / "out"
            src.mkdir()
            self._seed_notices(src)
            fat = fat_header([0x01000007, 0x0100000C])
            (src / "ollama").write_bytes(fat)

            def fake_run(cmd, check=True, stdout=None, stderr=None):
                out_path = pathlib.Path(cmd[cmd.index("-output") + 1])
                out_path.write_bytes(macho_header(0x0100000C, 64))
                return subprocess.CompletedProcess(cmd, 0)

            with (
                mock.patch.object(stage.sys, "platform", "darwin"),
                mock.patch.object(stage.shutil, "which", return_value="/usr/bin/lipo"),
                mock.patch.object(stage.subprocess, "run", side_effect=fake_run) as run_mock,
            ):
                stage.main(["--target", "darwin-arm64", "--prune-mlx", str(src), str(dest), str(LICENSE_SRC)])

            self.assertEqual(run_mock.call_count, 1)
            self.assertEqual(stage.macho_archs(str(dest / "ollama")), {"arm64"})
            audit_ollama_with_node(dest)

    def test_linux_x64_omits_cuda_rocm_and_quantize_retaining_notices(self):
        with tempfile.TemporaryDirectory() as tmpdir:
            tmp = pathlib.Path(tmpdir)
            src = tmp / "src"
            dest = tmp / "out"
            (src / "bin").mkdir(parents=True)
            (src / "lib" / "ollama" / "cuda_v12").mkdir(parents=True)
            (src / "lib" / "ollama" / "cuda_v13").mkdir(parents=True)
            (src / "lib" / "ollama" / "vulkan").mkdir(parents=True)
            self._seed_notices(src / "lib" / "ollama")
            (src / "bin" / "ollama").write_bytes(b"\x7fELFollama")
            (src / "bin" / "llama-quantize").write_bytes(b"\x7fELFquant")
            (src / "lib" / "ollama" / "cuda_v12" / "libggml-cuda.so").write_bytes(b"cuda")
            (src / "lib" / "ollama" / "vulkan" / "libggml-vulkan.so").write_bytes(b"vk")

            res = subprocess.run(
                ["python3", str(REPO / "packaging/ollama/stage.py"), "--target", "linux-x64", str(src), str(dest), str(LICENSE_SRC)],
                capture_output=True,
                text=True,
                check=True,
            )
            self.assertIn("omitted=cuda_v12,cuda_v13,llama-quantize", res.stdout)
            self.assertTrue((dest / "lib" / "ollama" / "vulkan" / "libggml-vulkan.so").is_file())
            self.assertFalse((dest / "bin" / "llama-quantize").exists())
            inventory = json.loads((dest / "RUNTIME_NOTICES.json").read_text(encoding="utf-8"))
            self.assertEqual(len(inventory["required"]), 6)
            audit_ollama_with_node(dest)

    def test_windows_x64_omits_cuda_and_quantize_retaining_windows_notices(self):
        with tempfile.TemporaryDirectory() as tmpdir:
            tmp = pathlib.Path(tmpdir)
            src = tmp / "src"
            dest = tmp / "out"
            (src / "lib" / "ollama" / "cuda_v12").mkdir(parents=True)
            (src / "lib" / "ollama" / "cuda_v13").mkdir(parents=True)
            self._seed_notices(src, windows=True)
            (src / "ollama.exe").write_bytes(b"MZollama")
            (src / "llama-quantize.exe").write_bytes(b"MZquant")

            res = subprocess.run(
                ["python3", str(REPO / "packaging/ollama/stage.py"), "--target", "win32-x64", str(src), str(dest), str(LICENSE_SRC)],
                capture_output=True,
                text=True,
                check=True,
            )
            self.assertIn("omitted=cuda_v12,cuda_v13,llama-quantize", res.stdout)
            self.assertFalse((dest / "llama-quantize.exe").exists())
            audit_ollama_with_node(dest)


if __name__ == "__main__":
    unittest.main()
