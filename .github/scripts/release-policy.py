"""Read release metadata without executing the tagged source or changing GitHub."""

import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile


INSTALLERS = (
    "obserp-windows-x64-setup.exe",
    "obserp-macos-arm64.dmg",
    "obserp-linux-amd64.tar.gz",
    "obserp-linux-amd64.AppImage",
)

# One CycloneDX SBOM per installer, listed in the signed SHA256SUMS.
SBOMS = tuple(f"{name}.cdx.json" for name in INSTALLERS)
SIGNATURE = "SHA256SUMS.sig"
# Trusted key from the default branch checkout, never from the tagged source.
SIGNERS = Path(__file__).resolve().parents[1] / "release-allowed-signers"
SIGNING_IDENTITY = "obserp-release"

# Same bytes as the obserp-* installers, for the 1.5.4 in-app updater filenames.
ALIASES = {
    "BoomBigNose-windows-x64-setup.exe": "obserp-windows-x64-setup.exe",
    "BoomBigNose-macos-arm64.dmg": "obserp-macos-arm64.dmg",
    "BoomBigNose-linux-amd64.tar.gz": "obserp-linux-amd64.tar.gz",
    "BoomBigNose-linux-amd64.AppImage": "obserp-linux-amd64.AppImage",
}


def tag_version(tag):
    number = r"(?:0|[1-9][0-9]*)"
    match = re.fullmatch(rf"(boombignose-v|v)({number}\.{number}\.{number})", tag)
    if not match:
        raise ValueError("Expected boombignose-vMAJOR.MINOR.PATCH or vMAJOR.MINOR.PATCH")
    return ("desktop" if match[1] == "boombignose-v" else "mobile", match[2])


def check_versions(kind, version, read):
    if kind == "mobile":
        rules = [("mobile/android/app/build.gradle.kts", r'^\s*versionName\s*=\s*"([0-9]+\.[0-9]+\.[0-9]+)"\s*$', version)]
    else:
        rules = [
            ("obserp/internal/update/version.go", r'const AppVersion\s*=\s*"([^"]+)"', version),
            ("packaging/macos/make-dmg.sh", r'<key>CFBundleShortVersionString</key>\s*<string>([^<]+)</string>', version),
            ("packaging/macos/make-dmg.sh", r'<key>CFBundleVersion</key>\s*<string>([^<]+)</string>', version),
            ("packaging/windows/obserp.nsi", r'^VIProductVersion\s+"([^"]+)"', version + ".0"),
            ("packaging/windows/obserp.nsi", r'^VIFileVersion\s+"([^"]+)"', version + ".0"),
            ("packaging/windows/obserp.nsi", r'^VIAddVersionKey /LANG=1033 "ProductVersion" "([^"]+)"', version),
            ("packaging/windows/obserp.nsi", r'^VIAddVersionKey /LANG=1033 "FileVersion" "([^"]+)"', version),
        ]
    for path, pattern, expected in rules:
        found = re.findall(pattern, read(path), re.MULTILINE)
        if found != [expected]:
            raise ValueError(f"{path}: expected one {expected} declaration, found {found}")


def git(*args):
    return subprocess.run(["git", *args], check=True, capture_output=True, text=True).stdout.strip()


def check_ancestry(tag):
    commit = git("rev-parse", "--verify", f"refs/tags/{tag}^{{commit}}")
    branches = git("for-each-ref", "--contains", commit, "--format=%(refname)",
                   "refs/remotes/origin/main", "refs/remotes/origin/release/").splitlines()
    if not any(b == "refs/remotes/origin/main" or b.startswith("refs/remotes/origin/release/") for b in branches):
        raise ValueError("Tag commit is not on main or a release/* branch")
    return commit


def check_checksums(directory):
    directory = Path(directory)
    sums = {}
    for line in (directory / "SHA256SUMS").read_text().splitlines():
        match = re.fullmatch(r"([0-9a-fA-F]{64}) [ *](.+)", line)
        if not match or match[2] in sums or match[2] not in {*INSTALLERS, *ALIASES, *SBOMS}:
            raise ValueError("SHA256SUMS must list each expected installer and SBOM exactly once")
        sums[match[2]] = match[1].lower()
    if not set(INSTALLERS).issubset(sums):
        raise ValueError("SHA256SUMS is missing expected installers")
    if not set(SBOMS).issubset(sums):
        raise ValueError("SHA256SUMS is missing an installer SBOM")
    for alias, original in ALIASES.items():
        if alias in sums and (original not in sums or sums[alias] != sums[original]):
            raise ValueError(f"SHA256SUMS alias {alias} must match {original}")
    for name, expected in sums.items():
        digest = hashlib.sha256()
        with (directory / name).open("rb") as asset:
            for chunk in iter(lambda: asset.read(1024 * 1024), b""):
                digest.update(chunk)
        if digest.hexdigest() != expected:
            raise ValueError(f"Checksum mismatch for {name}")
    check_sboms(directory, sums)


def check_sboms(directory, sums):
    for installer, name in zip(INSTALLERS, SBOMS):
        try:
            bom = json.loads((Path(directory) / name).read_text())
            hashes = bom["metadata"]["component"]["hashes"]
            components = bom["components"]
        except (ValueError, KeyError, TypeError) as error:
            raise ValueError(f"{name} is not a CycloneDX SBOM") from error
        if bom.get("bomFormat") != "CycloneDX" or bom.get("specVersion") != "1.6" or not components:
            raise ValueError(f"{name} is not a CycloneDX 1.6 SBOM")
        if hashes != [{"alg": "SHA-256", "content": sums[installer]}]:
            raise ValueError(f"{name} does not describe {installer}")


def check_signature(directory, signers=SIGNERS):
    lines = Path(signers).read_text().splitlines()
    if not any(line.strip() and not line.lstrip().startswith("#") for line in lines):
        raise ValueError("No trusted release signing key in .github/release-allowed-signers")
    with (Path(directory) / "SHA256SUMS").open("rb") as sums:
        result = subprocess.run(["ssh-keygen", "-Y", "verify", "-f", str(signers), "-I", SIGNING_IDENTITY,
                                 "-n", SIGNING_IDENTITY, "-s", str(Path(directory) / SIGNATURE)],
                                stdin=sums, capture_output=True, text=True)
    if result.returncode:
        raise ValueError("SHA256SUMS.sig does not verify against the trusted release key")


def check_release(tag, repo, event):
    response = subprocess.run(["gh", "api", f"repos/{repo}/releases/tags/{tag}"], capture_output=True, text=True)
    if response.returncode:
        if event == "push" and "HTTP 404" in response.stderr:
            return "No release exists yet; published asset check deferred."
        raise ValueError("Unable to read release metadata from GitHub")
    release = json.loads(response.stdout)
    if release["draft"]:
        return "Draft release; published asset check deferred."
    required = {*INSTALLERS, *SBOMS, "SHA256SUMS", SIGNATURE}
    names = [asset["name"] for asset in release["assets"]]
    if not required.issubset(names) or any(names.count(name) != 1 for name in required):
        raise ValueError("Published desktop release requires four installers, their SBOMs, SHA256SUMS and SHA256SUMS.sig")
    with tempfile.TemporaryDirectory() as directory:
        command = ["gh", "release", "download", tag, "--repo", repo, "--dir", directory]
        download = set(required)
        for name in names:
            if name in ALIASES:
                download.add(name)
        for name in sorted(download):
            command.extend(["--pattern", name])
        subprocess.run(command, check=True)
        check_checksums(directory)
        check_signature(directory)
    return "All four published installers and their SBOMs match the signed SHA256SUMS."


def main():
    rows = []
    try:
        tag = os.environ["RELEASE_TAG"]
        kind, version = tag_version(tag)
        rows.append(("Tag format", f"PASS {tag}"))
        commit = check_ancestry(tag)
        rows.append(("Allowed branch ancestry", f"PASS {commit}"))
        check_versions(kind, version, lambda path: git("show", f"{commit}:{path}"))
        rows.append(("Repository versions", f"PASS {kind} {version}"))
        if kind == "desktop":
            rows.append(("Published desktop assets", check_release(tag, os.environ["GH_REPO"], os.environ["RELEASE_EVENT"])))
        else:
            rows.append(("Mobile assets", "Not required by this policy."))
    except (ValueError, OSError, KeyError, subprocess.CalledProcessError) as error:
        rows.append(("Policy violation", "FAIL " + str(error).replace("\n", " ")))
        returncode = 1
    else:
        returncode = 0
    summary = "## Release policy\n\n| Check | Result |\n| --- | --- |\n"
    for check, result in rows:
        summary += f"| {check} | {result.replace('|', '&#124;')} |\n"
    print(summary)
    if os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as output:
            output.write(summary)
    return returncode


if __name__ == "__main__":
    raise SystemExit(main())
