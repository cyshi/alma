# Alma Community for Apple Silicon

## Publish from dev

1. Update NOTES.md and set version.txt to the version from the root package.json followed by a positive fourth component. For example, the first community build for 0.4.3223 is 0.4.3223.1. Use a version higher than the last published build.
2. Commit both files and push to dev on cyshi/alma. A change to version.txt, the workflow, or verify.py starts Alma Community in Actions. Keep dev at that commit until the draft is ready.
3. Check that both copies of the app passed the privacy tests. Confirm the draft targets the expected commit and contains only the DMG, ZIP, their two blockmaps, latest-mac.yml and SHA256SUMS. Review the release notes and source links. Never upload a locally signed app.
4. From the repository root, publish the reviewed draft as Latest.

```sh
gh release edit "cyshi-$(cat scripts/community/version.txt)" --repo cyshi/alma --draft=false --latest
curl -fsSL https://github.com/cyshi/alma/releases/latest/download/latest-mac.yml
```

## Install and update

Back up Alma data, quit other Alma builds and install Alma Community.app from the DMG. The app shares the data directory and port with Alma. Other builds need a manual switch. Future updates use this repository's latest release, so keep Latest on a compatible community release.

The app and bundled helpers use ad hoc signatures. No Apple account or signing secrets are needed. macOS may block the first launch. The updater checks the downloaded ZIP against the feed and verifies the app's identity and code signature. The feed and files come from the same GitHub account. Protect repository write access carefully because an ad hoc signature doesn't authenticate the publisher.
