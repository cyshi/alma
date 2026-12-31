"""Process the cloud reviewer's pinned request on GitHub Actions."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys

repo = 'cyshi/alma'
receipt = 'scripts/community/review.json'
version_file = 'scripts/community/version.txt'
notes_file = 'scripts/community/NOTES.md'
workflow = '.github/workflows/community-review.yml'
baseline = '2b00f3ccce4b547827bd5e9460baac58a0fb3d6a'
sha = os.environ['GITHUB_SHA']
repo_api = 'repos/' + repo + '/'
protected = re.compile(
    r'(^|[/_.-])(auth|token|password|secret|keychain|credential|telemetry|analytics|posthog|'
    r'updat\w*|swarm\w*|codex\w*|migrat\w*|permissions?|oauth|privacy|proxy|mesh|ssh|'
    r'payment|billing|sandbox|security|crypto|encryption|remote|upload|download|webhook)([/_.-]|$)', re.I)
allowed = re.compile(
    r'^(desktop-native/internal/(app/[^/]+\.go|i18n/locales/[^/]+\.json)|'
    r'shared/locales/[^/]+\.json|postmortem/[^/]+\.md|'
    r'server-go/internal/(herdr|herdrtranscript)/[^/]+\.go)$')


def check(ok, why):
    if not ok:
        raise SystemExit(why)


def cmd(*args):
    return subprocess.check_output(args, text=True).strip()


def git(*args):
    return cmd('git', *args)


def api(path):
    return json.loads(cmd('gh', 'api', repo_api + path))


def checked_id(value):
    check(isinstance(value, str) and re.fullmatch('[a-f0-9]{40}', value), 'Expected full commit SHA')
    return value


def ancestor(old, new):
    return subprocess.call(['git', 'merge-base', '--is-ancestor', old, new]) == 0


def paths(old, new):
    return set(git('diff', '--name-only', '--no-renames', old, new).splitlines())


def guard_release(previous):
    live = api('releases/latest')
    tag = 'cyshi-' + previous
    check(live['tag_name'] == tag, 'An earlier release needs attention')
    last = git('rev-parse', 'refs/tags/' + tag + '^{commit}')
    check(ancestor(last, sha), 'Latest release is not an ancestor of dev')
    permitted = {receipt, workflow, 'scripts/community/review.py', 'scripts/community/README.md'}
    check(paths(last, sha) <= permitted, 'Unreleased dev changes need separate review')


def prepare():
    before = checked_id(os.environ['BEFORE'])
    check(git('rev-list', '--parents', '-1', sha).split() == [sha, before] and paths(before, sha) == {receipt},
          'A review must be a single commit changing only review.json')
    check(api('commits/dev')['sha'] == sha, 'Review superseded')
    data = json.loads(Path(receipt).read_text())
    check(set(data) == {'since', 'through', 'fixes', 'pending', 'approved'}, 'Unexpected manifest fields')
    old = checked_id(data['since'])
    new = checked_id(data['through'])
    prior = {'through': baseline, 'pending': {}}
    # An identical manifest (format-only commit) retries a failed build.
    # Re-run the original scope checks, including every previous hold.
    pivot = before
    while git('ls-tree', pivot, '--', receipt):
        saved = json.loads(git('show', pivot + ':' + receipt))
        if saved != data:
            prior = saved
            break
        pivot = git('log', '-1', '--format=%H', pivot, '--', receipt) + '^'
    check(old == prior['through'], 'Review range must continue from previous snapshot')
    check(ancestor(old, new) and ancestor(new, 'upstream/main'), 'Not an upstream fast-forward')
    main = git('rev-parse', 'origin/main')
    check(main in (old, new), 'Diverged fork main')
    check(not any(p.startswith('.github/workflows/') for p in paths(old, new)),
          'Review workflow changes separately before syncing main')
    commits = git('rev-list', '--reverse', '--topo-order', old + '..' + new).splitlines()
    fixes, approved, pending = (data[k] for k in ('fixes', 'approved', 'pending'))
    check(all(isinstance(v, dict) for v in [fixes, approved, pending]), 'Expected SHA maps')
    for k in list(fixes) + list(approved) + list(pending):
        checked_id(k)
    check(set(fixes) <= set(commits), 'Fix outside the reviewed range')
    check(set(approved) <= set(prior['pending']), 'Only previously held commits may be approved')
    check(not (set(pending) & (set(fixes) | set(approved))), 'Held commits must stay out')
    check(all(v in ('F', 'R') for v in pending.values()), 'Use F or R for pending items')
    check(set(pending) - set(prior['pending']) <= set(commits), 'Unknown pending item')
    for k, v in prior['pending'].items():
        check(k in approved or pending.get(k) == v, 'Missing prior decision')
    for k in commits:
        title = git('show', '-s', '--format=%s', k)
        changed = paths(k + '^', k)
        if any(p.startswith(('desktop-native/', 'server-go/', 'electron/', 'shared/')) for p in changed):
            check(k in fixes or k in pending, 'Unclassified application change ' + k)
        if k not in fixes:
            continue
        check(re.match(r'^fix(?:\([^)]+\))?: ', title), 'Not a fix ' + k)
        check(changed and all(allowed.fullmatch(p) and not protected.search(p) for p in changed),
              'Path needs explicit approval ' + k)
        check(any(p.endswith('.go') and not p.endswith('_test.go') for p in changed), 'No code fix')
        check(len(changed) <= 20, 'Large change needs explicit approval')
    selected = {**approved, **fixes}
    for k, note in selected.items():
        check(ancestor(k, new) and len(git('rev-list', '--parents', '-1', k).split()) == 2,
              'Only individual upstream commits may be selected')
        check(isinstance(note, str) and re.fullmatch(r'[\w ，。、（）()／/·-]{3,120}', note),
              'Expected short plain release note')
        changed = paths(k + '^', k)
        check(not any(p.startswith(('.github/', 'scripts/', 'desktop-native/cmd/almapack/',
                                    'desktop-native/internal/nupdate/', '.git')) or
                      p in ('package.json', 'pnpm-lock.yaml') for p in changed),
              'Build and release changes require a separate reviewed change')
        check(not ancestor(k, sha) and not git('log', '-1', '--format=%H', '--fixed-strings',
              '--grep=(cherry picked from commit ' + k + ')', sha), 'Already picked ' + k)
    print('Reviewed', len(commits), 'new commits, selected', len(selected), 'held', len(pending))
    if selected:
        previous = Path(version_file).read_text().strip()
        guard_release(previous)
        base = json.loads(Path('package.json').read_text())['version']
        check(re.fullmatch(re.escape(base) + r'\.[1-9]\d*', previous), 'Check version series')
        version = base + '.' + str(int(previous.split('.')[-1]) + 1)
        ordered = [k for k in git('rev-list', '--topo-order', '--reverse', baseline + '..' + new).splitlines()
                   if k in selected]
        check(len(ordered) == len(selected), 'Missing upstream commits')
        for k in ordered:
            git('cherry-pick', '-x', k)
        Path(version_file).write_text(version + '\n')
        notes = Path(notes_file).read_text().splitlines()
        footer = next(i for i, line in enumerate(notes) if line.startswith('- 通过本仓库'))
        lines = [notes[0], ''] + ['- ' + selected[k] + ' (' + k[:9] + ')' for k in ordered]
        Path(notes_file).write_text('\n'.join(lines + notes[footer:]) + '\n')
        git('add', version_file, notes_file)
        git('commit', '-m', 'release(community): ' + version)
        check(api('commits/dev')['sha'] == sha, 'New review in progress')
        git('branch', 'reviewed', 'HEAD')
        git('bundle', 'create', 'runner.bundle', 'refs/heads/reviewed', '^' + sha)
        with open(os.environ['GITHUB_OUTPUT'], 'a') as out:
            print('candidate=' + git('rev-parse', 'HEAD'), file=out)
            print('version=' + version, file=out)
    if main != new:
        git('push', 'origin', new + ':refs/heads/main')


def publish():
    candidate = checked_id(os.environ['CANDIDATE'])
    version = os.environ['VERSION']
    tag = 'cyshi-' + version
    git('fetch', os.environ['RUNNER_TEMP'] + '/runner.bundle', 'refs/heads/reviewed')
    check(git('rev-parse', 'FETCH_HEAD') == candidate and ancestor(sha, candidate), 'Wrong candidate')
    check(git('show', candidate + ':' + version_file) == version, 'Wrong version')
    previous = Path(version_file).read_text().strip()
    guard_release(previous)
    stem = 'alma-' + version + '-mac-arm64.'
    files = [stem + x for x in ('zip', 'dmg', 'zip.blockmap', 'dmg.blockmap')] + ['latest-mac.yml']
    dist = Path('dist')
    check({p.name for p in dist.iterdir()} == set(files + ['SHA256SUMS']), 'Unexpected release assets')
    digests = {p.name: 'sha256:' + hashlib.sha256(p.read_bytes()).hexdigest() for p in dist.iterdir()}
    sums = ''.join(digests[name][7:] + '  ' + name + '\n' for name in files)
    check(sums == (dist / 'SHA256SUMS').read_text(), 'Checksum mismatch')
    notes = git('show', candidate + ':' + notes_file)
    tree = 'https://github.com/' + repo + '/tree/' + candidate
    notes += '\n\n[Source](' + tree + ') · [Licenses and corresponding sources](' + tree + '/scripts/community/SOURCES.md)'
    check(api('commits/dev')['sha'] in (sha, candidate), 'dev changed since the build')
    if api('commits/dev')['sha'] == sha:
        git('push', 'origin', candidate + ':refs/heads/dev')
    drafts = [x for x in api('releases') if x['tag_name'] == tag]
    if not drafts:
        cmd('gh', 'release', 'create', tag, '--repo', repo, '--target', candidate, '--draft',
            '--title', 'Alma Community ' + version + ' · macOS arm64', '--notes', notes,
            *[str(dist / name) for name in digests])
    draft, = [x for x in api('releases') if x['tag_name'] == tag]
    check(draft['draft'] and not draft['prerelease'] and draft['target_commitish'] == candidate
          and draft['body'].replace('\r\n', '\n').strip() == notes.strip(), 'Wrong draft')
    check({x['name']: x['digest'] for x in draft['assets']} == digests, 'Remote assets changed')
    check(not api('git/matching-refs/tags/' + tag), 'Unexpected pre-existing tag')
    check(api('commits/dev')['sha'] == candidate, 'New dev commit before publication')
    check(api('releases/latest')['tag_name'] == 'cyshi-' + previous, 'Latest changed')
    cmd('gh', 'release', 'edit', tag, '--repo', repo, '--draft=false', '--latest')
    check(api('releases/latest')['tag_name'] == tag and api('git/ref/tags/' + tag)['object']['sha'] == candidate,
          'Verify published release')
    url = 'https://github.com/' + repo + '/releases/latest/download/'
    feed = subprocess.check_output(['curl', '--fail', '--silent', '--show-error', '--location',
                                    '--retry', '5', '--retry-all-errors', '--max-time', '60',
                                    url + 'latest-mac.yml'])
    check(feed == (dist / 'latest-mac.yml').read_bytes(), 'Public update feed differs')
    for ext in ('zip', 'dmg'):
        cmd('curl', '--fail', '--silent', '--show-error', '--head', '--location',
            '--retry', '4', '--retry-all-errors', '--max-time', '60', url + stem + ext)
    print('Verified public feed and both download URLs')
    print('Published https://github.com/' + repo + '/releases/tag/' + tag)


if __name__ == '__main__':
    check(os.environ['GITHUB_REPOSITORY'] == repo and os.environ['GITHUB_REF'] == 'refs/heads/dev',
          'Only cyshi/alma dev')
    {'prepare': prepare, 'publish': publish}[sys.argv[1]]()
