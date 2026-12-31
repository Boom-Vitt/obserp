import os
import tempfile
import unittest
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import stage  # noqa: E402


class AudioStageTest(unittest.TestCase):
    def test_manifest_is_valid(self):
        data = stage.load_manifest()
        ids = {c["id"] for c in data["components"]}
        self.assertEqual(ids, {"whisper-cli", "sherpa-onnx"})

    def test_verify_rejects_symlink_and_digest_mismatch(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            bin_path = root / "whisper-cli"
            bin_path.write_bytes(b"whisper-stub")
            digest = stage.sha256_file(bin_path)

            notices = stage.verify_and_emit_notices(root, {"whisper-cli": digest})
            self.assertEqual(len(notices["files"]), 1)
            self.assertTrue((root / "AUDIO_NOTICES.json").is_file())

            with self.assertRaises(ValueError):
                stage.verify_and_emit_notices(root, {"whisper-cli": "0" * 64})

            link_path = root / "sherpa-link"
            os.symlink(bin_path, link_path)
            with self.assertRaises(ValueError):
                stage.verify_and_emit_notices(root, {"sherpa-link": digest})


if __name__ == "__main__":
    unittest.main()
