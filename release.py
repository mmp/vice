#!/usr/bin/env python3
"""Automate cutting a vice release."""

import os
import re
import subprocess
import sys
import time
from datetime import date


def run(cmd, **kwargs):
    """Run a command and return its output, exiting on failure."""
    result = subprocess.run(cmd, shell=True, capture_output=True, text=True, **kwargs)
    if result.returncode != 0:
        print(f"Command failed: {cmd}")
        if result.stderr:
            print(result.stderr)
        sys.exit(1)
    return result.stdout.strip()


def get_latest_tag():
    """Get the most recent release tag."""
    output = run("git tag --sort=-v:refname")
    for line in output.splitlines():
        if re.match(r'^v0\.\d+\.\d+$', line):
            return line
    print("Error: no existing v0.xx.yy tags found")
    sys.exit(1)


def parse_version(tag):
    """Parse v0.xx.yy into (xx, yy)."""
    m = re.match(r'^v0\.(\d+)\.(\d+)$', tag)
    if not m:
        return None
    return int(m.group(1)), int(m.group(2))


def validate_tag(tag):
    """Validate the release tag is well-formed and a proper version bump."""
    if not tag.startswith("v0."):
        print(f"Error: tag must start with 'v0.' (got '{tag}')")
        sys.exit(1)

    new_ver = parse_version(tag)
    if new_ver is None:
        print(f"Error: tag must be of the form v0.xx.yy (got '{tag}')")
        sys.exit(1)

    latest = get_latest_tag()
    old_ver = parse_version(latest)
    new_major, new_minor = new_ver
    old_major, old_minor = old_ver

    is_major_bump = (new_major == old_major + 1 and new_minor == 0)
    is_minor_bump = (new_major == old_major and new_minor == old_minor + 1)

    if not (is_major_bump or is_minor_bump):
        print(f"Error: tag {tag} is not a valid bump from {latest}")
        print(f"  Expected either v0.{old_major + 1}.0 (major) or v0.{old_major}.{old_minor + 1} (minor)")
        sys.exit(1)

    return latest


def check_wx():
    """Exit if the committed resources/wx lacks weather that the scenarios use."""
    if run("git status --porcelain -- resources/wx"):
        print("Error: resources/wx has uncommitted changes; commit them before releasing")
        sys.exit(1)
    print(run("go run ./cmd/checkwx"))


def parse_whatsnew_md(path):
    """Parse whatsnew.md, combining all sections (beta1, beta2, final).

    Returns a list of (text, children) tuples where children is a list of
    strings (empty for leaf items).
    """
    with open(path) as f:
        lines = f.readlines()

    # First pass: identify which top-level items have nested children
    has_children = set()
    for i, line in enumerate(lines):
        if re.match(r'^  - ', line):
            for j in range(i - 1, -1, -1):
                if re.match(r'^- ', lines[j]):
                    has_children.add(j)
                    break

    items = []
    current_parent_idx = None

    for i, line in enumerate(lines):
        stripped = line.rstrip('\n')

        if re.match(r'^--', stripped):
            continue

        if re.match(r'^- ', stripped):
            text = stripped[2:]
            if i in has_children:
                current_parent_idx = len(items)
                items.append((text, []))
            else:
                current_parent_idx = None
                items.append((text, []))
        elif re.match(r'^  - ', stripped):
            text = stripped[4:]
            if current_parent_idx is not None:
                items[current_parent_idx][1].append(text)
            else:
                items.append((text, []))

    return items


def flatten_items(items):
    """Flatten structured items into a flat list with parent prefix for children."""
    flat = []
    for text, children in items:
        if children:
            prefix = text.rstrip().rstrip(':') + ':'
            for child in children:
                flat.append(prefix + ' ' + child)
        else:
            flat.append(text)
    return flat


def is_backshop(item):
    """Return whether a changelog item is one of backshop's."""
    return re.match(r'^Backshop:', item) is not None


def go_string_literal(item):
    """Return a changelog item as a Go string literal."""
    if '`' in item:
        # Backticks in the item rule out a raw string, so escape it instead.
        escaped = item.replace('\\', '\\\\').replace('"', '\\"')
        return f'\t"{escaped}",'
    return f'\t`{item}`,'


def append_whatsnew_go(path, items):
    """Add the given items to the end of a whatsnew.go's list of strings."""
    with open(path) as f:
        content = f.read()

    idx = content.rfind('}')
    if idx == -1:
        print(f"Warning: {path} was not modified (closing brace not found)")
        return

    entries = '\n'.join(go_string_literal(item) for item in items)
    content = content[:idx].rstrip() + '\n' + entries + '\n}' + content[idx + 1:]
    with open(path, 'w') as f:
        f.write(content)

    subprocess.run(['gofmt', '-w', path], check=True)
    print(f"  Updated {path}")


def update_whatsnew_go(items):
    """Add the items that are about vice itself to its whatsnew.go."""
    items = [item for item in items
             if not re.match(r'^Facility [Ee]ngineering:', item) and not is_backshop(item)]
    append_whatsnew_go("cmd/vice/whatsnew.go", items)


def update_backshop_whatsnew_go(items):
    """Add the backshop items to backshop's whatsnew.go."""
    items = [re.sub(r'^Backshop:\s*', '', item) for item in items if is_backshop(item)]
    if items:
        append_whatsnew_go("cmd/backshop/whatsnew.go", items)


def update_metainfo_xml(tag, items):
    """Add a new release entry to Vice.metainfo.xml."""
    path = "linux/io.github.mmp.Vice.metainfo.xml"
    with open(path) as f:
        content = f.read()

    version = tag[1:]  # strip leading 'v'
    today = date.today().isoformat()

    # Build list items
    li_items = '\n'.join(f'          <li>{escape_xml(item)}</li>' for item in items)

    new_release = f'''    <release version="{version}" date="{today}">
      <url type="details">https://pharr.org/vice/#release-{version}</url>
      <description>
        <ul>
{li_items}
        </ul>
      </description>
    </release>'''

    # Insert after <releases>
    if '<releases>\n' not in content:
        print(f"Error: could not find <releases> in {path}")
        sys.exit(1)
    content = content.replace('<releases>\n', f'<releases>\n{new_release}\n', 1)

    with open(path, 'w') as f:
        f.write(content)
    print(f"  Updated {path}")


def escape_xml(text):
    """Escape special XML characters and strip markdown backticks."""
    text = text.replace('&', '&amp;')
    text = text.replace('<', '&lt;')
    text = text.replace('>', '&gt;')
    text = text.replace('"', '&quot;')
    # Strip markdown backticks (not valid in AppStream XML)
    text = text.replace('`', '')
    return text


def update_website(tag, old_tag, items):
    """Update website/index.html: download links and release history."""
    path = "website/index.html"
    with open(path) as f:
        content = f.read()

    version = tag[1:]  # e.g., "0.14.2"

    def replace(old, new):
        nonlocal content
        if old not in content:
            print(f"Error: could not find {old!r} in {path}")
            sys.exit(1)
        content = content.replace(old, new)

    # 1. Update download links (Windows and Mac)
    for suffix in ('installer.msi', 'osx.zip'):
        replace(f'releases/download/{old_tag}/Vice-{old_tag}-{suffix}',
                f'releases/download/{tag}/Vice-{tag}-{suffix}')
    for platform in ('Windows', 'Mac'):
        replace(f'Download Vice {old_tag} for {platform}',
                f'Download Vice {tag} for {platform}')

    # 2. Add release history entry. The sidebar submenu is generated at load
    # time by assets/js/sidebar.js from the data-nav-title attributes.
    today_str = date.today().strftime("%-d %b %Y")

    li_lines = []
    for text, children in items:
        if children:
            li_lines.append(f'              <li>{escape_html(text)}')
            li_lines.append('                <ul>')
            for child in children:
                li_lines.append(f'                  <li>{escape_html(child)}</li>')
            li_lines.append('                </ul>')
            li_lines.append('              </li>')
        else:
            li_lines.append(f'              <li>{escape_html(text)}</li>')

    li_items = '\n'.join(li_lines)

    new_section = f'''
            <h3 id="release-{version}" data-nav-title="{version}">{version} ({today_str})</h3>
            <ul>
{li_items}
            </ul>
'''

    # Insert after the Release History heading
    marker = '<h2 class="section-heading">Release History</h2>'
    replace(marker, marker + '\n' + new_section)

    with open(path, 'w') as f:
        f.write(content)
    print(f"  Updated {path}")


def update_facility_engineering(tag, old_tag):
    """Update website/facility-engineering.html: the Backshop.app download link."""
    path = "website/facility-engineering.html"
    with open(path) as f:
        content = f.read()

    def replace(old, new):
        nonlocal content
        if old not in content:
            print(f"Error: could not find {old!r} in {path}")
            sys.exit(1)
        content = content.replace(old, new)

    replace(f'releases/download/{old_tag}/Backshop-{old_tag}-osx.zip',
            f'releases/download/{tag}/Backshop-{tag}-osx.zip')
    replace(f'Download Backshop {old_tag} for Mac',
            f'Download Backshop {tag} for Mac')

    with open(path, 'w') as f:
        f.write(content)
    print(f"  Updated {path}")


def escape_html(text):
    """Escape special HTML characters, but preserve backtick-code as <code>."""
    text = text.replace('&', '&amp;')
    text = text.replace('<', '&lt;')
    text = text.replace('>', '&gt;')
    text = text.replace('"', '&quot;')
    # Convert `code` to <code>code</code>
    text = re.sub(r'`([^`]+)`', r'<code>\1</code>', text)
    return text


def wait_for_approval():
    """Pause for manual review."""
    print()
    print("=" * 60)
    print("Files have been updated. Please review the changes:")
    print("  - cmd/vice/whatsnew.go")
    print("  - cmd/backshop/whatsnew.go")
    print("  - linux/io.github.mmp.Vice.metainfo.xml")
    print("  - website/index.html")
    print("  - website/facility-engineering.html")
    print()
    print("Make any manual edits now.")
    print("=" * 60)
    response = input("Ready to commit, publish, and tag? [y/N] ")
    if response.lower() != 'y':
        print("Aborted.")
        sys.exit(0)


def commit(tag):
    """Commit the release changes on master."""
    version = tag[1:]
    # Print and clear whatsnew.md
    with open("whatsnew.md") as f:
        contents = f.read()
    if contents:
        print("whatsnew.md contents:")
        print(contents)
    with open("whatsnew.md", 'w') as f:
        pass
    run("git add cmd/vice/whatsnew.go cmd/backshop/whatsnew.go "
        "linux/io.github.mmp.Vice.metainfo.xml website/index.html "
        "website/facility-engineering.html whatsnew.md")
    run(f'git commit -m "Release {version}"')
    print(f"  Committed Release {version}")


def publish_and_tag(tag):
    """Publish master to the public repository and tag the published release commit.

    The tag goes on public/master rather than on master: the CI release build
    runs only for tags pushed to the public repository, and master's commits
    hold private files."""
    version = tag[1:]
    print("Publishing to GitHub...")
    # git push-public pushes master to origin after it pushes to public.
    run("git push-public")
    run("git fetch public")
    subject = run("git log -1 --format=%s public/master")
    if subject != f"Release {version}":
        print(f"Error: public/master is '{subject}', not 'Release {version}'. Tag the release manually.")
        sys.exit(1)
    run(f"git tag {tag} public/master")
    run(f"git push public {tag}")
    run(f"git push origin {tag}")
    print(f"  Published master and pushed {tag}")


def push_website():
    """Sync website to cloudflare repo and push."""
    print("Pushing website...")
    run("rsync -a --delete --exclude beta/ ~/vice/master/website/ ~/web/cloudflare/pharr.org/vice")
    run("git add -A", cwd=os.path.expanduser("~/web/cloudflare/pharr.org"))
    run('git commit -m update', cwd=os.path.expanduser("~/web/cloudflare/pharr.org"))
    run("git push", cwd=os.path.expanduser("~/web/cloudflare/pharr.org"))
    print("  Website pushed")


def monitor_github_actions(tag):
    """Monitor the GitHub Actions workflow triggered by the tag push."""
    print()
    print(f"Monitoring GitHub Actions for {tag}...")
    print()

    # Wait a moment for the workflow to be triggered
    time.sleep(5)

    # Find the CI workflow run for this tag
    for attempt in range(12):
        result = subprocess.run(
            f'gh run list --repo mmp/vice --workflow ci.yml --limit 5 --json databaseId,headBranch,status,conclusion,name',
            shell=True, capture_output=True, text=True
        )
        if result.returncode != 0:
            print("  Waiting for workflow to appear...")
            time.sleep(10)
            continue

        import json
        runs = json.loads(result.stdout)
        run_id = None
        for r in runs:
            if r.get('headBranch') == tag or r.get('headBranch') == tag[1:]:
                run_id = r['databaseId']
                break

        if run_id:
            break

        print("  Waiting for CI workflow to appear...")
        time.sleep(10)

    if not run_id:
        print("  Could not find workflow run. Check manually:")
        print(f"  https://github.com/mmp/vice/actions")
        return

    print(f"  Found workflow run: https://github.com/mmp/vice/actions/runs/{run_id}")
    print()

    # Poll for completion
    last_status = {}
    while True:
        result = subprocess.run(
            f'gh run view {run_id} --repo mmp/vice --json status,conclusion,jobs',
            shell=True, capture_output=True, text=True
        )
        if result.returncode != 0:
            time.sleep(15)
            continue

        import json
        data = json.loads(result.stdout)

        # Print job status updates
        for job in data.get('jobs', []):
            name = job.get('name', 'unknown')
            status = job.get('status', 'unknown')
            conclusion = job.get('conclusion', '')
            current = f"{status}/{conclusion}" if conclusion else status

            if last_status.get(name) != current:
                last_status[name] = current
                if conclusion == 'success':
                    print(f"  ✓ {name}: SUCCESS")
                elif conclusion == 'failure':
                    print(f"  ✗ {name}: FAILED")
                elif status == 'in_progress':
                    print(f"  ⋯ {name}: running...")
                elif status == 'queued':
                    print(f"  ⋯ {name}: queued")

        overall_status = data.get('status', '')
        overall_conclusion = data.get('conclusion', '')

        if overall_status == 'completed':
            print()
            if overall_conclusion == 'success':
                print("BUILD SUCCESSFUL on all platforms!")
                print(f"Release: https://github.com/mmp/vice/releases/tag/{tag}")
            else:
                print(f"BUILD FINISHED with conclusion: {overall_conclusion}")
                print(f"Check: https://github.com/mmp/vice/actions/runs/{run_id}")
            break

        time.sleep(15)


def main():
    if len(sys.argv) != 2:
        print(f"Usage: {sys.argv[0]} <tag>")
        print("  e.g., release.py v0.14.2")
        sys.exit(1)

    tag = sys.argv[1]

    os.chdir(os.path.expanduser("~/vice/master"))

    old_tag = validate_tag(tag)
    print(f"Releasing {tag} (previous: {old_tag})")

    check_wx()

    # Parse whatsnew.md
    structured_items = parse_whatsnew_md("whatsnew.md")
    if not structured_items:
        print("Error: no items found in whatsnew.md")
        sys.exit(1)

    flat_items = flatten_items(structured_items)
    print(f"Found {len(flat_items)} changelog items")
    print()

    # Update files
    print("Updating files...")
    update_whatsnew_go(flat_items)
    update_backshop_whatsnew_go(flat_items)
    update_metainfo_xml(tag, flat_items)
    update_website(tag, old_tag, structured_items)
    update_facility_engineering(tag, old_tag)

    # Pause for review
    wait_for_approval()

    # The website links to the release's binaries, so it goes up only after
    # the tag that builds them.
    commit(tag)
    publish_and_tag(tag)
    push_website()

    # Monitor CI
    monitor_github_actions(tag)


if __name__ == "__main__":
    main()
