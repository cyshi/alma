# Alma Community for Apple Silicon

## Automated releases from reviewed changes

A push to `dev` that changes only `scripts/community/review.json` starts Community review. It verifies the reviewed range, fast-forwards the mirror on `main`, then applies only selected commits to a disposable candidate from `dev`. The unattended workflow requires the packaging, updater, desktop, Herdr and Swarm tests, native startup verification and checks on both archives. GitHub Intel Macs run the native smoke test on an Intel build from the same candidate and cross-compile the published Apple Silicon app. This does not exercise the arm64 binary on Apple Silicon.

### Validation record for 0.4.3223.2

The release scope for [aec126b94](https://github.com/yetone/alma/commit/aec126b94ca4f697f6b0d20c066eb9b562b716dc) is limited to the sidebar. This release alone uses all 20 tests in the four affected test files, the native smoke test, community packaging and updater tests, and the normal architecture, signature, privacy and distribution checks. Keep the full suites required for subsequent unattended releases.

Open issues from the [full run](https://github.com/cyshi/alma/actions/runs/52976071343):

- The desktop suite timed out after 25 minutes. It reported failures in `TestAlmaGuideSkillMatchesTheApp`, `TestBotRoomCapsuleOutlivesASnapshot` and `TestButtonsDrawThroughMgBtn`. The remaining tests did not finish.
- Herdr reported `TestPiSlashBracketedPasteAndPickerClose` and `TestCoreSourceGolden` on both the candidate and 0.4.3223.1. The baseline also reported `TestClaudeModelsRouteListed` in one run. These failures are unresolved.

[The unmodified upstream baseline](https://github.com/cyshi/alma/actions/runs/52987289749/job/164060819281) at `2b00f3ccc` reproduced all five named candidate failures on an Intel Mac. The [previous desktop build](https://github.com/cyshi/alma/actions/runs/52982331615/job/164048645442) reproduced the three desktop failures. The [backend repeat](https://github.com/cyshi/alma/actions/runs/52976071343/job/164043868722) matched both Herdr failures exactly on the candidate and the previous version. This comparison did not determine the cause of the suite timeout or test the newest upstream revision. The diagnostic job records test outcomes, so its completion status alone does not imply the tests passed.

## Manual publishing from dev

1. Update NOTES.md and set version.txt to the version from the root package.json followed by a positive fourth component. For example, the first community build for 0.4.3223 is 0.4.3223.1. Use a version higher than the last published build.
2. Commit both files and push to dev on cyshi/alma. A change to version.txt, the workflow, or verify.py starts Alma Community in Actions. Keep dev at that commit until the draft is ready.
3. Check that both copies of the app passed the privacy tests. Confirm the draft targets the expected commit and contains only the DMG, ZIP, their two blockmaps, latest-mac.yml and SHA256SUMS. Review the release notes and source links. Never upload a locally signed app.
4. The GitHub Mac cross-compiles for arm64 and checks binary architectures. On an Apple Silicon Mac, download the reviewed draft, verify its checksums, and run the native self-test with temporary data before publishing.

```sh
(
  set -eu
  version=$(cat scripts/community/version.txt)
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  cd "$work"
  gh release download "cyshi-$version" --repo cyshi/alma
  shasum -a 256 -c SHA256SUMS
  ditto -x -k "alma-$version-mac-arm64.zip" .
  codesign --verify --deep --strict 'Alma Community.app'
  mkdir home data
  HOME="$work/home" ALMA_SELFTEST_DATA_DIR="$work/data" ALMA_SELFTEST_REPORT="$work/report.json" \
    ALMA_PORT= ALMA_SERVER_CMD= ALMA_DATA_DIR= 'Alma Community.app/Contents/MacOS/Alma Community' --self-test
)
```

5. From the repository root, publish the reviewed draft as Latest.

```sh
gh release edit "cyshi-$(cat scripts/community/version.txt)" --repo cyshi/alma --draft=false --latest
curl -fsSL https://github.com/cyshi/alma/releases/latest/download/latest-mac.yml
```

## Install and update

Back up Alma data, quit other Alma builds and install Alma Community.app from the DMG. The app shares the data directory and port with Alma. Other builds need a manual switch. Future updates use this repository's latest release, so keep Latest on a compatible community release.

The app and bundled helpers use ad hoc signatures. No Apple account or signing secrets are needed. macOS may block the first launch. The updater checks the downloaded ZIP against the feed and verifies the app's identity and code signature. The feed and files come from the same GitHub account. Protect repository write access carefully because an ad hoc signature doesn't authenticate the publisher.
