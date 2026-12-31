"""Verify both distribution formats on an ephemeral GitHub-hosted Mac."""
from pathlib import Path
import base64
import hashlib
import json
import os
import plistlib
import re
import subprocess
import tempfile

def run(*args):
    return subprocess.check_output(args, stderr=subprocess.STDOUT, text=True)

def require(condition, message):
    if not condition:
        raise SystemExit(message)

version = Path("scripts/community/version.txt").read_text().strip()
base = json.loads(Path("package.json").read_text())["version"]
require(re.fullmatch(re.escape(base) + r"\.[1-9]\d*", version), "Invalid community version")
build = Path("desktop-native/build/package")
release = build / "release"
feed = release / "latest-mac.yml"
archive = release / f"alma-{version}-mac-arm64.zip"
blockmap = release / (archive.name + ".blockmap")
dmg = release / f"alma-{version}-mac-arm64.dmg"
dmg_map = release / (dmg.name + ".blockmap")
app_name = "Alma Community.app"
meta = json.loads(Path("desktop-native/build/.pack/darwin-arm64/mygo.json").read_text())
target = "https://github.com/cyshi/alma/releases/latest/download/"
require({p.name for p in release.iterdir()} == {p.name for p in (archive, dmg, blockmap, dmg_map, feed)}, "Unexpected release files")

def check_app(app):
    run("codesign", "--verify", "--deep", "--strict", app)
    info = plistlib.loads((app / "Contents/Info.plist").read_bytes())
    require(info["CFBundleIdentifier"] == "com.cyshi.alma.community" and
            info["CFBundleShortVersionString"] == version, "Wrong app identity or version")
    resources = app / "Contents/Resources"
    config = (resources / "app-update.yml").read_text()
    require(f"url: '{target}'" in config and "channel: latest" in config, "Wrong update source")
    for name in ("Alma", "AGPL-3.0", "MyGo", "Node", "sources"):
        require((resources / "Licenses" / (name + ".txt")).stat().st_size > 500, "Missing license " + name)
    helpers = meta["macos"]["helperEntitlements"]
    require(helpers, "No helper executables")
    for component in [app, *(resources / p for p in helpers)]:
        sig = run("codesign", "-dvv", component)
        require("Signature=adhoc" in sig and "Authority=" not in sig, "Unexpected signing identity on " + component.name)
    for p in app.rglob("*"):
        if p.is_symlink():
            require(not os.path.isabs(os.readlink(p)) and app.resolve() in p.resolve().parents, "Non-portable symlink")
        elif p.is_file():
            require(p.name not in {".env", ".npmrc", ".gitconfig", "chat_threads.db", "device-id", "ui-prefs.json"}
                    and p.suffix.lower() not in {".p12", ".p8", ".mobileprovision", ".provisionprofile"},
                    "Private file in bundle: " + p.name)
    print(f"Verified {app.name} {version}, including {len(helpers)} ad hoc helper signatures")

def digest(p, algo):
    h = hashlib.new(algo)
    with p.open("rb") as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b""):
            h.update(chunk)
    return h

text = feed.read_text()
require(text.startswith(f"version: {version}\nproduct: alma-native\nfiles:\n"), "Wrong update feed")
for file, index in [(archive, blockmap), (dmg, dmg_map)]:
    checksum = base64.b64encode(digest(file, "sha512").digest()).decode()
    if checksum.startswith("+"):
        checksum = "'" + checksum + "'"
    entry = f"  - url: {file.name}\n    sha512: {checksum}\n    size: {file.stat().st_size}\n"
    require(entry in text, "Invalid feed entry " + file.name)
    require(index.stat().st_size > 0, "Missing blockmap")
with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    run("ditto", "-x", "-k", archive, root)
    check_app(root / app_name)
    mount = root / "mounted"
    run("hdiutil", "attach", "-nobrowse", "-readonly", "-mountpoint", mount, dmg)
    try:
        check_app(mount / app_name)
    finally:
        run("hdiutil", "detach", mount)
(release / "SHA256SUMS").write_text("".join(
    f"{digest(p, 'sha256').hexdigest()}  {p.name}\n" for p in (archive, dmg, blockmap, dmg_map, feed)))
