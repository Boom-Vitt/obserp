import hashlib
import importlib.util
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("policy", Path(__file__).with_name("release-policy.py"))
policy = importlib.util.module_from_spec(spec)
spec.loader.exec_module(policy)
ROOT = Path(__file__).resolve().parents[2]


def write_release(directory, names=policy.INSTALLERS, sbom=None):
    """Fake installers, one minimal SBOM per installer, and their SHA256SUMS lines."""
    lines = []
    for name in names:
        data = name.encode()
        (directory / name).write_bytes(data)
        lines.append(f"{hashlib.sha256(data).hexdigest()}  {name}\n")
    for installer in policy.INSTALLERS:
        digest = hashlib.sha256(installer.encode()).hexdigest()
        bom = sbom(installer, digest) if sbom else {"bomFormat": "CycloneDX", "specVersion": "1.6", "components": [{"name": "x"}],
                                                    "metadata": {"component": {"hashes": [{"alg": "SHA-256", "content": digest}]}}}
        data = json.dumps(bom).encode()
        (directory / f"{installer}.cdx.json").write_bytes(data)
        lines.append(f"{hashlib.sha256(data).hexdigest()}  {installer}.cdx.json\n")
    return lines


def keygen(directory, name):
    subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", name, "-f", str(directory / name)], check=True)
    return " ".join((directory / f"{name}.pub").read_text().split()[:2])


def sign(directory, key):
    subprocess.run(["ssh-keygen", "-q", "-Y", "sign", "-f", str(key), "-n", "obserp-release", str(directory / "SHA256SUMS")],
                   check=True, stdin=subprocess.DEVNULL, capture_output=True)


class ReleasePolicyTest(unittest.TestCase):
    def test_strict_tags(self):
        self.assertEqual(policy.tag_version("boombignose-v1.2.3"), ("desktop", "1.2.3"))
        self.assertEqual(policy.tag_version("v0.0.1"), ("mobile", "0.0.1"))
        for tag in ("v01.2.3", "v1.2", "v1.2.3-beta", "boombignose-v1.2.3+1", "v1.2.3\n", "x;touch file"):
            with self.subTest(tag=tag), self.assertRaises(ValueError):
                policy.tag_version(tag)

    def test_current_desktop_sources_and_each_mismatch(self):
        read = lambda path: (ROOT / path).read_text()
        version = policy.re.findall(r'const AppVersion\s*=\s*"([^"]+)"', read("obserp/internal/update/version.go"))[0]
        policy.check_versions("desktop", version, read)
        for path in ("obserp/internal/update/version.go",
                     "packaging/macos/make-dmg.sh", "packaging/windows/obserp.nsi"):
            with self.subTest(path=path), self.assertRaises(ValueError):
                policy.check_versions("desktop", version, lambda p: read(p).replace(version, "99.99.99") if p == path else read(p))

    def test_mobile_build_number(self):
        read = lambda path: (ROOT / path).read_text()
        version = policy.re.findall(r'const AppVersion\s*=\s*"([^"]+)"', read("obserp/internal/update/version.go"))[0]
        policy.check_versions("mobile", version, read)
        policy.check_versions("mobile", "1.2.3", lambda _: '        versionName = "1.2.3"\n')
        with self.assertRaises(ValueError):
            policy.check_versions("mobile", "1.2.4", lambda _: '        versionName = "1.2.3"\n')
        with self.assertRaises(ValueError):
            policy.check_versions("mobile", "1.2.3", lambda _: '        versionName = "1.2.3-beta"\n')

    def test_tag_ancestry_in_real_git_repository(self):
        with tempfile.TemporaryDirectory() as directory:
            def git(*args):
                return subprocess.run(["git", "-C", directory, *args], check=True, capture_output=True, text=True).stdout.strip()
            git("init", "-b", "main")
            git("-c", "user.name=CI", "-c", "user.email=ci@example.invalid", "commit", "--allow-empty", "-m", "base")
            git("tag", "v1.0.0")
            git("update-ref", "refs/remotes/origin/main", "HEAD")
            with patch.object(policy, "git", git):
                policy.check_ancestry("v1.0.0")
                git("checkout", "--orphan", "unrelated")
                git("-c", "user.name=CI", "-c", "user.email=ci@example.invalid", "commit", "--allow-empty", "-m", "other")
                git("tag", "v2.0.0")
                with self.assertRaises(ValueError):
                    policy.check_ancestry("v2.0.0")
                git("update-ref", "refs/remotes/origin/release/2.0", "HEAD")
                policy.check_ancestry("v2.0.0")

    def test_checksums_reject_tampering_and_unsafe_manifests(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            lines = write_release(directory)
            sums = directory / "SHA256SUMS"
            sums.write_text("".join(lines))
            policy.check_checksums(directory)
            (directory / policy.INSTALLERS[0]).write_text("tampered")
            with self.assertRaisesRegex(ValueError, "Checksum mismatch"):
                policy.check_checksums(directory)
            for manifest in ("".join(lines[1:]), "".join(lines + [lines[0]]),
                             "".join(lines).replace(policy.INSTALLERS[0], "../outside"), "invalid"):
                sums.write_text(manifest)
                with self.assertRaises(ValueError):
                    policy.check_checksums(directory)

    def test_checksums_allow_matching_legacy_aliases(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            lines = write_release(directory)
            for alias, original in policy.ALIASES.items():
                data = original.encode()
                (directory / alias).write_bytes(data)
                lines.append(f"{hashlib.sha256(data).hexdigest()}  {alias}\n")
            sums = directory / "SHA256SUMS"
            sums.write_text("".join(lines))
            policy.check_checksums(directory)
            mismatch = lines.copy()
            mismatch[-1] = mismatch[-1].replace(mismatch[-1].split()[0], "0" * 64, 1)
            sums.write_text("".join(mismatch))
            with self.assertRaisesRegex(ValueError, "alias"):
                policy.check_checksums(directory)

    def test_release_without_matching_sboms_fails(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            lines = write_release(directory)
            sums = directory / "SHA256SUMS"
            sums.write_text("".join(lines[:len(policy.INSTALLERS)]))
            with self.assertRaisesRegex(ValueError, "missing an installer SBOM"):
                policy.check_checksums(directory)
            for sbom, message in ((lambda name, digest: {"bomFormat": "CycloneDX", "specVersion": "1.6", "components": [{}],
                                                         "metadata": {"component": {"hashes": [{"alg": "SHA-256", "content": "0" * 64}]}}},
                                   "does not describe"),
                                  (lambda name, digest: {"bomFormat": "SPDX"}, "not a CycloneDX"),
                                  (lambda name, digest: [], "not a CycloneDX")):
                sums.write_text("".join(write_release(directory, sbom=sbom)))
                with self.subTest(message=message), self.assertRaisesRegex(ValueError, message):
                    policy.check_checksums(directory)

    @unittest.skipUnless(shutil.which("node"), "node is required to run the SBOM generator")
    def test_generated_sboms_satisfy_the_policy(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            for name in policy.INSTALLERS:
                (directory / name).write_bytes(name.encode())
            subprocess.run(["node", str(ROOT / ".github/scripts/release-sbom.mjs"), str(directory), *policy.INSTALLERS],
                           check=True, capture_output=True)
            names = [*policy.INSTALLERS, *policy.SBOMS]
            (directory / "SHA256SUMS").write_text("".join(
                f"{hashlib.sha256((directory / name).read_bytes()).hexdigest()}  {name}\n" for name in names))
            policy.check_checksums(directory)

    @unittest.skipUnless(shutil.which("ssh-keygen"), "OpenSSH ssh-keygen is required")
    def test_signature_must_verify_against_the_trusted_key(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            (directory / "SHA256SUMS").write_text("".join(write_release(directory)))
            signers = directory / "allowed_signers"
            signers.write_text(f'obserp-release namespaces="obserp-release" {keygen(directory, "trusted")}\n')
            keygen(directory, "other")
            sign(directory, directory / "trusted")
            policy.check_signature(directory, signers)
            comments = directory / "comments"
            comments.write_text("# no key yet\n\n")
            with self.assertRaisesRegex(ValueError, "No trusted release signing key"):
                policy.check_signature(directory, comments)
            (directory / "SHA256SUMS").write_text((directory / "SHA256SUMS").read_text() + "\n")
            with self.assertRaisesRegex(ValueError, "does not verify"):
                policy.check_signature(directory, signers)
            sign(directory, directory / "other")
            with self.assertRaisesRegex(ValueError, "does not verify"):
                policy.check_signature(directory, signers)
            (directory / "SHA256SUMS.sig").unlink()
            with self.assertRaisesRegex(ValueError, "does not verify"):
                policy.check_signature(directory, signers)

    def test_draft_and_incomplete_published_release(self):
        def response(data):
            return subprocess.CompletedProcess([], 0, policy.json.dumps(data), "")
        with patch.object(policy.subprocess, "run", return_value=response({"draft": True})):
            self.assertIn("deferred", policy.check_release("boombignose-v1.2.3", "owner/repo", "release"))
        with patch.object(policy.subprocess, "run", return_value=response({"draft": False, "assets": []})):
            with self.assertRaisesRegex(ValueError, "four installers"):
                policy.check_release("boombignose-v1.2.3", "owner/repo", "release")
        unsigned = [{"name": name} for name in (*policy.INSTALLERS, "SHA256SUMS")]
        with patch.object(policy.subprocess, "run", return_value=response({"draft": False, "assets": unsigned})):
            with self.assertRaisesRegex(ValueError, "their SBOMs"):
                policy.check_release("boombignose-v1.2.3", "owner/repo", "release")
        missing = subprocess.CompletedProcess([], 1, "", "HTTP 404")
        with patch.object(policy.subprocess, "run", return_value=missing):
            self.assertIn("deferred", policy.check_release("boombignose-v1.2.3", "owner/repo", "push"))
            with self.assertRaises(ValueError):
                policy.check_release("boombignose-v1.2.3", "owner/repo", "release")


if __name__ == "__main__":
    unittest.main()
