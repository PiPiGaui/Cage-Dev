"""Publish a verified local Android build to the Cage Dev GitHub release channel."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import time

REPO = "PiPiGaui/Cage-Dev-Releases"
OWNER = REPO.split("/")[0]
ASSET = "CageDev-android-arm64.apk"
SIGNING_CERTIFICATE_SHA256 = "ed9bbaf9496fd294bbf6e3a96b4c7137ddafa70ab3ed29e1455c7aa94900b2b3"
ROOT = Path(__file__).resolve().parents[2]


def run(*args):
    return subprocess.check_output([str(arg) for arg in args], text=True).strip()


def api(resource):
    sep = "&" if "?" in resource else "?"
    return json.loads(run("gh", "api", "-H", "Cache-Control: no-cache", f"{resource}{sep}fresh={time.time_ns()}"))


def assets_for(release_id):
    return {asset["name"]: asset for asset in api(f"repos/{REPO}/releases/{release_id}/assets")}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("notes", type=Path, help="Release notes in Markdown")
    parser.add_argument("--expected-sha256", required=True, help="SHA-256 of the audited release APK")
    args = parser.parse_args()
    notes = args.notes.resolve(strict=True)
    code = int((ROOT / "mobile/android/VERSION_CODE").read_text())
    version = (ROOT / "VERSION").read_text().strip() + f"-dev.{code}"
    tag = "v" + version
    apk = ROOT / f"mobile/.build/android/CageDev-{version}-android-arm64.apk"
    sha = hashlib.sha256(apk.read_bytes()).hexdigest()
    if sha != args.expected_sha256.lower():
        parser.error("APK does not match the audited SHA-256")
    if run("gh", "api", "user", "--jq", ".login") != OWNER:
        parser.error(f"GitHub release must be published by {OWNER}")
    sdk = Path(os.environ["ANDROID_HOME"]) / "build-tools" / os.environ.get("CAGE_BUILD_TOOLS", "36.0.0")
    signatures = run(sdk / "apksigner", "verify", "--verbose", "--print-certs", apk)
    certs = re.findall(r"^Signer #\d+ certificate SHA-256 digest: ([a-fA-F0-9]{64})$", signatures, re.M)
    if [cert.lower() for cert in certs] != [SIGNING_CERTIFICATE_SHA256]:
        parser.error("APK is not signed with the established Cage Dev Android certificate")
    run(sdk / "zipalign", "-c", "-P", "16", "4", apk)
    metadata = run(sdk / "aapt", "dump", "badging", apk).splitlines()[0]
    for field in ("name='com.ruanyoutech.cage.mobile'", f"versionName='{version}'", f"versionCode='{code}'"):
        if field not in metadata:
            parser.error("APK metadata does not match the current Cage Dev Android version")
    releases = json.loads(run("gh", "api", "--paginate", "--slurp", f"repos/{REPO}/releases?per_page=100&fresh={time.time_ns()}"))
    existing = None
    for release in (item for page in releases for item in page):
        if release["tag_name"] == tag:
            existing = release
        build = re.fullmatch(r"v\d+\.\d+\.\d+-dev\.(\d+)", release["tag_name"])
        if not release["draft"] and not release["prerelease"] and build and int(build[1]) > code:
            parser.error("A newer build is already published")
    if existing is None:
        head = api(f"repos/{REPO}/commits/main")["sha"]
        run("gh", "release", "create", tag, "--repo", REPO, "--draft", "--target", head,
            "--title", f"Cage Dev {version} · Android", "--notes-file", notes)
        release_id = run("gh", "release", "view", tag, "--repo", REPO,
                         "--json", "databaseId", "--jq", ".databaseId")
        existing = api(f"repos/{REPO}/releases/{int(release_id)}")
    if existing["author"]["login"] != OWNER or existing["prerelease"]:
        parser.error("Unexpected release owner or release type")
    with tempfile.TemporaryDirectory(prefix="cage-public-release-") as directory:
        public = Path(directory)
        shutil.copyfile(apk, public / ASSET)
        (public / "SHA256SUMS").write_text(f"{sha}  {ASSET}\n", encoding="ascii")
        expected = {name: ("sha256:" + hashlib.sha256((public / name).read_bytes()).hexdigest(),
                           (public / name).stat().st_size) for name in (ASSET, "SHA256SUMS")}
        recorded = assets_for(existing["id"])
        if set(recorded) - set(expected):
            parser.error("Unexpected files attached to this release")
        for name in expected:
            if name not in recorded:
                if not existing["draft"]:
                    parser.error("Published release is missing an asset")
                run("gh", "release", "upload", tag, str(public / name), "--repo", REPO)
        recorded = assets_for(existing["id"])
        for name, (digest, size) in expected.items():
            asset = recorded[name]
            if (asset["digest"], asset["size"], asset["state"]) != (digest, size, "uploaded"):
                parser.error(f"GitHub verification failed for {name}")
    if existing["draft"]:
        run("gh", "release", "edit", tag, "--repo", REPO, "--draft=false", "--latest")
    print(f"https://github.com/{REPO}/releases/tag/{tag}")


if __name__ == "__main__":
    main()
