#!/usr/bin/env python3
"""User-facing changelog & GitHub Release notes generator for Agent HUD."""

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

# Non-user-facing Conventional Commit types skipped by default unless marked breaking.
SKIP_TYPES = {"chore", "ci", "build", "test", "style", "refactor"}

# Internal engineering / workflow scopes skipped when all commit scopes are internal.
SKIP_SCOPES = {
    "release",
    "worktree",
    "plan",
    "spec",
    "specs",
    "spec-dev",
    "adr",
    "adrs",
    "acceptance",
    "delivery",
    "roadmap",
    "review",
    "test",
    "tests",
    "ci",
    "cd",
    "workflow",
    "workflows",
    "benchmark",
    "benchmarks",
    "deps",
    "deps-dev",
    "lint",
    "linter",
    "internal",
    "meta",
    "repo",
}

# Noise commit subjects skipped unless marked breaking.
SKIP_SUBJECT_RE = re.compile(
    r"^(?:"
    r"merge\b|"
    r"wip\b|"
    r"(?:fixup|squash|amend)!|"
    r"bump\s+version\b|"
    r"go\s+mod\s+tidy\b|"
    r"v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$"
    r")",
    re.IGNORECASE,
)

# Explicit opt-out markers in commit subject or body/footer.
SKIP_DIRECTIVE_RE = re.compile(
    r"(?:\[(?:skip\s+changelog|changelog\s+skip|no\s+changelog)\]|"
    r"^\s*(?:changelog|release-notes)\s*:\s*(?:ignore|skip|none)\s*$)",
    re.IGNORECASE | re.MULTILINE,
)

# Internal task / ticket scopes stripped from rendered output while keeping the commit.
HIDDEN_SCOPE_PATTERNS = (
    re.compile(r"^t\d+(?:\.\d+)*$", re.IGNORECASE),
    re.compile(r"^(?:task|step|phase|subtask|story|epic|ticket|issue|pr|gh)[-_#]?\d+$", re.IGNORECASE),
    re.compile(r"^P[0-4]$"),
    re.compile(r"^[A-Z]{2,10}-\d+$"),
    re.compile(r"^#?\d+$"),
)
HIDDEN_SCOPES = {"regression", "general", "misc", "other", "all", "root"}

# Accidental leading task/ticket prefixes inside commit descriptions (e.g. "[T02] add ...", "T03: add ...").
LEADING_TASK_PREFIX_RE = re.compile(
    r"^(?:"
    r"\[(?:[Tt]\d+(?:\.\d+)*|(?i:task|step|phase|ticket)[-_]?\d+|[A-Z]{2,10}-\d+)\]"
    r"|\((?:[Tt]\d+(?:\.\d+)*|(?i:task|step|phase|ticket)[-_]?\d+|[A-Z]{2,10}-\d+)\)"
    r"|(?:T\d+(?:\.\d+)*|(?i:task|step|phase|ticket)[-_]?\d+|[A-Z]{2,10}-\d+)"
    r")\s*[-:]?\s+"
)

SECTION_ORDER = [
    ("breaking", "Breaking Changes / 破坏性变更"),
    ("security", "Security / 安全修复"),
    ("feat", "Features / 新增功能"),
    ("perf", "Performance / 性能优化"),
    ("fix", "Bug Fixes / 问题修复"),
    ("docs", "Documentation / 文档更新"),
    ("revert", "Reverts / 回滚"),
    ("other", "Other Changes / 其他变更"),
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


def is_hidden_scope(token: str) -> bool:
    if token.lower() in HIDDEN_SCOPES:
        return True
    return any(pat.match(token) for pat in HIDDEN_SCOPE_PATTERNS)


def normalize_scope(raw_scope: str) -> tuple[str, bool]:
    """Return (display_scope, skip_commit_by_scope).

    - If every scope token is in SKIP_SCOPES, returns ("", True).
    - Otherwise drops SKIP_SCOPES and internal task/tracking IDs (e.g. T01, T02, T03)
      and formats remaining user-facing scopes cleanly.
    """
    tokens = [t.strip() for t in raw_scope.split(",") if t.strip()]
    if not tokens:
        return ("", False)
    if all(t.lower() in SKIP_SCOPES for t in tokens):
        return ("", True)
    visible: list[str] = []
    seen: set[str] = set()
    for tok in tokens:
        low = tok.lower()
        if low in SKIP_SCOPES or is_hidden_scope(tok) or low in seen:
            continue
        seen.add(low)
        visible.append(tok)
    return (", ".join(visible), False)


def clean_description(desc: str) -> str:
    cleaned = desc.strip()
    while True:
        updated = LEADING_TASK_PREFIX_RE.sub("", cleaned, count=1).strip()
        if updated == cleaned or not updated:
            break
        cleaned = updated
    if not cleaned:
        return desc.strip()
    first_word = cleaned.split(None, 1)[0]
    if first_word.isascii() and first_word.isalpha() and first_word.islower():
        cleaned = cleaned[0].upper() + cleaned[1:]
    return cleaned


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
        if not subject:
            continue
        if SKIP_DIRECTIVE_RE.search(subject) or SKIP_DIRECTIVE_RE.search(body):
            continue

        m = CONV_RE.match(subject)
        if m:
            ctype = m.group("type").lower()
            raw_scope = (m.group("scope") or "").strip()
            raw_desc = m.group("desc").strip()
            breaking = bool(m.group("bang")) or ("BREAKING CHANGE:" in body) or ("BREAKING-CHANGE:" in body)
            scope, skipped_by_scope = normalize_scope(raw_scope)
            if not breaking and (ctype in SKIP_TYPES or skipped_by_scope):
                continue
            desc = clean_description(raw_desc)
        else:
            breaking = ("BREAKING CHANGE:" in body) or ("BREAKING-CHANGE:" in body)
            if not breaking and SKIP_SUBJECT_RE.match(subject):
                continue
            ctype = "other"
            scope = ""
            desc = clean_description(subject)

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
    if item.ctype in {"sec", "security"}:
        return "security"
    if item.ctype in {"feat", "feature", "polish"}:
        return "feat"
    if item.ctype == "perf":
        return "perf"
    if item.ctype == "fix":
        if item.scope.lower() in {"docs", "doc", "readme"}:
            return "docs"
        return "fix"
    if item.ctype in {"docs", "doc"}:
        return "docs"
    if item.ctype == "revert":
        return "revert"
    return "other"


def format_bullet(item: CommitItem, bucket: str, repo_url: str) -> str:
    desc = PR_REF_RE.sub(lambda m: f"([#{m.group(1)}]({repo_url}/pull/{m.group(1)}))", item.desc)
    commit_link = f"[`{item.short_sha}`]({repo_url}/commit/{item.full_sha})"
    scope = item.scope
    if bucket == "docs" and scope.lower() in {"docs", "doc"}:
        scope = ""
    if scope:
        return f"- **{scope}**: {desc} ({commit_link})"
    return f"- {desc} ({commit_link})"


def render_full_changelog_line(version: str, from_tag: str, repo_url: str) -> str:
    if from_tag:
        return f"**Full Changelog**: [{from_tag}...{version}]({repo_url}/compare/{from_tag}...{version})"
    return f"**Full Changelog**: [{version}]({repo_url}/commits/{version})"


def load_markdown_fragment(path: pathlib.Path, version: str) -> str:
    text = path.read_text(encoding="utf-8").strip()
    if not text:
        return ""
    # Strip an optional top-level release heading so it isn't duplicated in CHANGELOG.md or Release body.
    lines = text.splitlines()
    if lines and re.match(
        rf"^#{{1,2}}\s+(?:Agent HUD\s+)?(?:\[)?{re.escape(version)}(?:\])?(?:\s+-\s+\d{{4}}-\d{{2}}-\d{{2}})?\s*$",
        lines[0].strip(),
        re.IGNORECASE,
    ):
        text = "\n".join(lines[1:]).strip()
    return text


def render_section_body(
    version: str,
    from_tag: str,
    items: list[CommitItem],
    repo_url: str,
    highlights: str = "",
) -> str:
    grouped: dict[str, list[CommitItem]] = {key: [] for key, _ in SECTION_ORDER}
    for item in items:
        grouped[bucket_for(item)].append(item)

    blocks: list[str] = []
    if highlights.strip():
        blocks.append(highlights.strip())

    for key, title in SECTION_ORDER:
        entries = grouped[key]
        if not entries:
            continue
        lines = [f"### {title}", ""]
        lines.extend(format_bullet(it, key, repo_url) for it in entries)
        blocks.append("\n".join(lines))

    if not blocks:
        blocks.append("### Maintenance / 维护更新\n\n- Internal maintenance and reliability improvements. / 内部维护与稳定性改进。")

    blocks.append(render_full_changelog_line(version, from_tag, repo_url))
    return "\n\n".join(blocks)


def render_checksums_block(
    checksums_path: pathlib.Path,
    version: str,
    repo_url: str,
    include_quick_install: bool = True,
) -> str:
    rows: list[tuple[str, str]] = []
    for raw_line in checksums_path.read_text(encoding="utf-8").splitlines():
        m = SHA_LINE_RE.match(raw_line.strip())
        if m:
            rows.append((pathlib.PurePosixPath(m.group("name")).name, m.group("sha").lower()))
    if not rows:
        return ""
    ver_no_v = version.lstrip("v")
    lines: list[str] = []
    if include_quick_install:
        lines.extend(
            [
                "### Quick Install / 快速安装",
                "",
                "```bash",
                "# Install via standalone script (fail-closed SHA-256 verified) / 独立脚本安装（强制 SHA-256 校验）",
                f"AGENT_HUD_VERSION={ver_no_v} ./scripts/install.sh",
                "```",
                "",
            ]
        )
    lines.extend(
        [
            "<details>",
            "<summary>Verification &amp; Checksums (SHA-256) / 产物校验与 SHA-256</summary>",
            "",
            f"Verify any downloaded archive or binary against [`checksums.txt`]({repo_url}/releases/download/{version}/checksums.txt)（使用 `checksums.txt` 校验已下载的压缩包或二进制文件）：",
            "",
            "```bash",
            f"curl -fsSLO {repo_url}/releases/download/{version}/checksums.txt",
            "shasum -a 256 -c checksums.txt --ignore-missing",
            "```",
            "",
            "| Artifact | SHA-256 |",
            "| :--- | :--- |",
        ]
    )
    for name, sha in sorted(rows):
        lines.append(f"| `{name}` | `{sha}` |")
    lines.extend(["", "</details>"])
    return "\n".join(lines)


def update_changelog_file(changelog_path: pathlib.Path, version: str, date_str: str, section_body: str) -> None:
    new_section = f"## [{version}] - {date_str}\n\n{section_body.strip()}\n"
    header = (
        "# Changelog / 更新日志\n\n"
        "All notable changes to **Agent HUD** are documented in this file. / 本文档记录 **Agent HUD** 的所有重要版本变更。\n\n"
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
    parser = argparse.ArgumentParser(description="Generate clean user-facing changelog & release notes from git history.")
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
    parser.add_argument(
        "--curated-notes-file",
        default="",
        help="Optional Markdown file replacing auto-generated commit sections (auto-discovered at .github/release-notes/<version>.md)",
    )
    parser.add_argument(
        "--highlights-file",
        default="",
        help="Optional Markdown highlights prepended above auto-generated sections (auto-discovered at .github/release-notes/<version>-highlights.md)",
    )
    parser.add_argument(
        "--no-auto-curated",
        action="store_true",
        help="Disable auto-discovery of .github/release-notes/<version>[|-highlights].md",
    )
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

    curated_path = pathlib.Path(args.curated_notes_file) if args.curated_notes_file.strip() else None
    highlights_path = pathlib.Path(args.highlights_file) if args.highlights_file.strip() else None
    if not args.no_auto_curated:
        auto_dir = repo_root / ".github" / "release-notes"
        if curated_path is None:
            candidate = auto_dir / f"{version}.md"
            if candidate.is_file():
                curated_path = candidate
        if highlights_path is None:
            candidate = auto_dir / f"{version}-highlights.md"
            if candidate.is_file():
                highlights_path = candidate

    if curated_path is not None:
        curated_body = load_markdown_fragment(curated_path, version)
        if not curated_body:
            print(f"error: curated notes file is empty: {curated_path}", file=sys.stderr)
            return 2
        if "**Full Changelog**" not in curated_body:
            section_body = f"{curated_body}\n\n{render_full_changelog_line(version, from_tag, repo_url)}"
        else:
            section_body = curated_body
    else:
        highlights = load_markdown_fragment(highlights_path, version) if highlights_path is not None else ""
        items = collect_commits(repo_root, from_tag, args.to_ref)
        section_body = render_section_body(version, from_tag, items, repo_url, highlights=highlights)

    notes_parts = [f"## Agent HUD {version}", "", section_body]
    if args.checksums:
        include_quick_install = not re.search(r"^###\s+Quick Install\b", section_body, re.MULTILINE)
        chk_block = render_checksums_block(
            pathlib.Path(args.checksums),
            version,
            repo_url,
            include_quick_install=include_quick_install,
        )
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
