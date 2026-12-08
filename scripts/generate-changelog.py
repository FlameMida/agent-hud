#!/usr/bin/env python3
"""Conventional-Commits changelog synthesizer for CHANGELOG.md and GitHub Releases."""

from __future__ import annotations

import argparse
import datetime
import os
import pathlib
import re
import subprocess
import sys
from dataclasses import dataclass

CONV_RE = re.compile(r"^(?P<type>[a-zA-Z]+)(?:\((?P<scope>[^)]+)\))?(?P<bang>!)?:\s+(?P<desc>.+)$")
SEMVER_RE = re.compile(
    r"^v?(?P<major>0|[1-9]\d*)\.(?P<minor>0|[1-9]\d*)\.(?P<patch>0|[1-9]\d*)"
    r"(?:-(?P<prerelease>[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$"
)
PR_REF_RE = re.compile(r"\(#(\d+)\)")
SHA_LINE_RE = re.compile(r"^(?P<sha>[0-9a-fA-F]{64})\s+\*?(?P<name>\S+)$")

SKIP_SCOPES = {"release", "worktree"}
SECTION_ORDER = [
    ("breaking", "Breaking Changes"),
    ("feat", "Features"),
    ("perf", "Performance"),
    ("fix", "Bug Fixes"),
    ("ci", "CI & Release"),
    ("docs", "Documentation"),
    ("maint", "Maintenance & Refactoring"),
    ("other", "Other Changes"),
]


@dataclass
class CommitItem:
    full_sha: str
    short_sha: str
    subject: str
    body: str
    ctype: str
    scope: str
    desc: str
    breaking: bool


def run_git(repo_root: pathlib.Path, args: list[str]) -> str:
    res = subprocess.run(
        ["git", *args],
        cwd=str(repo_root),
        capture_output=True,
        text=True,
        check=True,
    )
    return res.stdout


def semver_key(tag: str) -> tuple[int, int, int, int, str]:
    m = SEMVER_RE.match(tag.strip())
    if not m:
        return (-1, -1, -1, 0, "")
    pre = m.group("prerelease") or ""
    return (int(m.group("major")), int(m.group("minor")), int(m.group("patch")), 1 if not pre else 0, pre)


def detect_previous_tag(repo_root: pathlib.Path, target_version: str, to_ref: str) -> str:
    try:
        out = run_git(repo_root, ["tag", "--merged", to_ref, "--list", "v*"])
    except subprocess.CalledProcessError:
        return ""
    candidates: list[str] = []
    for line in out.splitlines():
        t = line.strip()
        if not t or t == target_version or not SEMVER_RE.match(t):
            continue
        candidates.append(t)
    if not candidates:
        return ""
    candidates.sort(key=semver_key)
    return candidates[-1]


def infer_repo_url(repo_root: pathlib.Path, explicit: str) -> str:
    if explicit.strip():
        return explicit.strip().rstrip("/")
    gh_repo = os.environ.get("GITHUB_REPOSITORY", "").strip()
    if gh_repo:
        server = os.environ.get("GITHUB_SERVER_URL", "https://github.com").strip().rstrip("/")
        return f"{server}/{gh_repo}"
    try:
        remote = run_git(repo_root, ["remote", "get-url", "origin"]).strip()
    except subprocess.CalledProcessError:
        remote = ""
    if remote.startswith("git@github.com:"):
        slug = remote[len("git@github.com:") :].removesuffix(".git")
        return f"https://github.com/{slug}"
    if remote.startswith("https://") or remote.startswith("http://"):
        return remote.removesuffix(".git").rstrip("/")
    return "https://github.com/FlameMida/agent-hud"


def collect_commits(repo_root: pathlib.Path, from_tag: str, to_ref: str) -> list[CommitItem]:
    rev_range = f"{from_tag}..{to_ref}" if from_tag else to_ref
    fmt = "%H%x1f%h%x1f%s%x1f%b%x1e"
    out = run_git(repo_root, ["log", "--no-merges", f"--format={fmt}", rev_range])
    items: list[CommitItem] = []
    for rec in out.split("\x1e"):
        rec = rec.strip("\r\n")
        if not rec:
            continue
        parts = rec.split("\x1f")
        if len(parts) < 4:
            continue
        full_sha, short_sha, subject, body = (p.strip() for p in parts[:4])
        if not subject or subject.startswith("Merge "):
            continue
        m = CONV_RE.match(subject)
        if m:
            ctype = m.group("type").lower()
            scope = (m.group("scope") or "").strip()
            desc = m.group("desc").strip()
            breaking = bool(m.group("bang")) or ("BREAKING CHANGE:" in body) or ("BREAKING-CHANGE:" in body)
            if ctype == "chore" and scope.lower() in SKIP_SCOPES:
                continue
        else:
            ctype = "other"
            scope = ""
            desc = subject
            breaking = ("BREAKING CHANGE:" in body) or ("BREAKING-CHANGE:" in body)
        items.append(
            CommitItem(
                full_sha=full_sha,
                short_sha=short_sha,
                subject=subject,
                body=body,
                ctype=ctype,
                scope=scope,
                desc=desc,
                breaking=breaking,
            )
        )
    return items


def bucket_for(item: CommitItem) -> str:
    if item.breaking:
        return "breaking"
    if item.ctype == "feat":
        return "feat"
    if item.ctype == "perf":
        return "perf"
    if item.ctype == "fix":
        return "fix"
    if item.ctype in {"ci", "build"}:
        return "ci"
    if item.ctype == "docs":
        return "docs"
    if item.ctype in {"refactor", "chore", "test", "style"}:
        return "maint"
    return "other"


def format_bullet(item: CommitItem, repo_url: str) -> str:
    desc = PR_REF_RE.sub(lambda m: f"([#{m.group(1)}]({repo_url}/pull/{m.group(1)}))", item.desc)
    commit_link = f"[`{item.short_sha}`]({repo_url}/commit/{item.full_sha})"
    if item.scope:
        return f"- **{item.scope}**: {desc} ({commit_link})"
    return f"- {desc} ({commit_link})"


def render_section_body(
    version: str,
    from_tag: str,
    items: list[CommitItem],
    repo_url: str,
) -> str:
    grouped: dict[str, list[CommitItem]] = {key: [] for key, _ in SECTION_ORDER}
    for item in items:
        grouped[bucket_for(item)].append(item)

    blocks: list[str] = []
    for key, title in SECTION_ORDER:
        entries = grouped[key]
        if not entries:
            continue
        lines = [f"### {title}", ""]
        lines.extend(format_bullet(it, repo_url) for it in entries)
        blocks.append("\n".join(lines))

    if not blocks:
        blocks.append("### Maintenance & Refactoring\n\n- Routine release maintenance.")

    if from_tag:
        blocks.append(f"**Full Changelog**: [{from_tag}...{version}]({repo_url}/compare/{from_tag}...{version})")
    else:
        blocks.append(f"**Full Changelog**: [{version}]({repo_url}/commits/{version})")

    return "\n\n".join(blocks)


def render_checksums_block(checksums_path: pathlib.Path, version: str, repo_url: str) -> str:
    rows: list[tuple[str, str]] = []
    for raw_line in checksums_path.read_text(encoding="utf-8").splitlines():
        m = SHA_LINE_RE.match(raw_line.strip())
        if m:
            rows.append((pathlib.PurePosixPath(m.group("name")).name, m.group("sha").lower()))
    if not rows:
        return ""
    ver_no_v = version.lstrip("v")
    lines = [
        "### Verification & Checksums (SHA-256)",
        "",
        "| Artifact | SHA-256 |",
        "| :--- | :--- |",
    ]
    for name, sha in sorted(rows):
        lines.append(f"| `{name}` | `{sha}` |")
    lines.extend(
        [
            "",
            "### Quick Install",
            "",
            "```bash",
            f"# Verify downloaded archive or binary against checksums.txt ({version})",
            f"curl -fsSLO {repo_url}/releases/download/{version}/checksums.txt",
            "shasum -a 256 -c checksums.txt --ignore-missing",
            "",
            "# Or install via standalone script (fail-closed SHA-256 verified)",
            f"AGENT_HUD_VERSION={ver_no_v} ./scripts/install.sh",
            "```",
        ]
    )
    return "\n".join(lines)


def update_changelog_file(changelog_path: pathlib.Path, version: str, date_str: str, section_body: str) -> None:
    new_section = f"## [{version}] - {date_str}\n\n{section_body.strip()}\n"
    header = (
        "# Changelog\n\n"
        "All notable changes to **Agent HUD** are documented in this file.\n\n"
        "This project adheres to [Semantic Versioning](https://semver.org/) and "
        "[Conventional Commits](https://www.conventionalcommits.org/).\n\n"
        "## [Unreleased]\n"
    )

    if not changelog_path.exists():
        changelog_path.write_text(header + "\n" + new_section, encoding="utf-8")
        return

    existing = changelog_path.read_text(encoding="utf-8")
    # Idempotently replace an existing section for this exact version if present.
    existing_ver_re = re.compile(
        rf"^## \[{re.escape(version)}\][^\n]*\n.*?(?=^## \[|\Z)",
        re.MULTILINE | re.DOTALL,
    )
    if existing_ver_re.search(existing):
        updated = existing_ver_re.sub(new_section + "\n", existing, count=1)
        changelog_path.write_text(updated.rstrip() + "\n", encoding="utf-8")
        return

    unreleased_re = re.compile(r"^(## \[Unreleased\][^\n]*\n(?:.*?(?=^## \[|\Z)))", re.MULTILINE | re.DOTALL)
    m = unreleased_re.search(existing)
    if m:
        prefix = existing[: m.start()] + "## [Unreleased]\n\n"
        suffix = existing[m.end() :].lstrip("\n")
        combined = prefix + new_section + ("\n" + suffix if suffix else "")
        changelog_path.write_text(combined.rstrip() + "\n", encoding="utf-8")
        return

    changelog_path.write_text(header + "\n" + new_section + "\n" + existing.lstrip("\n"), encoding="utf-8")


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Generate categorized changelog & release notes from git history.")
    parser.add_argument("--repo-root", default=".", help="Path to git repository root")
    parser.add_argument("--version", required=True, help="Target release version tag (e.g. v1.0.0)")
    parser.add_argument("--from-tag", default="", help="Optional previous tag (auto-detected if omitted)")
    parser.add_argument("--to-ref", default="HEAD", help="Upper git ref bound (default: HEAD)")
    parser.add_argument(
        "--date",
        default=datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%d"),
        help="Release date YYYY-MM-DD (default: UTC today)",
    )
    parser.add_argument("--repo-url", default="", help="Repository URL for commit/PR/compare links")
    parser.add_argument("--checksums", default="", help="Optional dist/checksums.txt to append to release notes")
    parser.add_argument("--notes-out", default="", help="Write standalone GitHub Release notes Markdown here")
    parser.add_argument("--update-changelog", default="", help="Update/prepend CHANGELOG.md at this path")
    args = parser.parse_args(argv)

    repo_root = pathlib.Path(args.repo_root).resolve()
    version = args.version.strip()
    if not version.startswith("v"):
        version = "v" + version
    if not SEMVER_RE.match(version):
        print(f"error: invalid SemVer tag {version!r}", file=sys.stderr)
        return 2

    from_tag = args.from_tag.strip() or detect_previous_tag(repo_root, version, args.to_ref)
    repo_url = infer_repo_url(repo_root, args.repo_url)
    items = collect_commits(repo_root, from_tag, args.to_ref)
    section_body = render_section_body(version, from_tag, items, repo_url)

    notes_parts = [f"## Agent HUD {version}", "", section_body]
    if args.checksums:
        chk_block = render_checksums_block(pathlib.Path(args.checksums), version, repo_url)
        if chk_block:
            notes_parts.extend(["", chk_block])
    full_notes = "\n".join(notes_parts).rstrip() + "\n"

    if args.notes_out:
        out_path = pathlib.Path(args.notes_out)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(full_notes, encoding="utf-8")

    if args.update_changelog:
        update_changelog_file(pathlib.Path(args.update_changelog), version, args.date, section_body)

    if not args.notes_out and not args.update_changelog:
        sys.stdout.write(full_notes)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
