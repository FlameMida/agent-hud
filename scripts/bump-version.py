#!/usr/bin/env python3
"""SemVer resolver, manifest version synchronizer, and built-in SHA-256 injector for agent-hud releases."""

from __future__ import annotations

import argparse
import json
import pathlib
import re
import subprocess
import sys

SEMVER_RE = re.compile(
    r"^v?(?P<major>0|[1-9]\d*)\.(?P<minor>0|[1-9]\d*)\.(?P<patch>0|[1-9]\d*)"
    r"(?:-(?P<prerelease>[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$"
)
CONV_RE = re.compile(r"^(?P<type>[a-zA-Z]+)(?:\([^)]*\))?(?P<bang>!)?:\s+.+")
SHA256_LINE_RE = re.compile(r"^(?P<sha>[0-9a-fA-F]{64})\s+\*?(?P<name>\S+)$")

BINARY_TARGETS: dict[str, tuple[str, str]] = {
    "agent-hud-darwin-arm64": ("darwin", "arm64"),
    "agent-hud-darwin-amd64": ("darwin", "amd64"),
    "agent-hud-linux-arm64": ("linux", "arm64"),
    "agent-hud-linux-amd64": ("linux", "amd64"),
    "agent-hud-windows-arm64.exe": ("windows", "arm64"),
    "agent-hud-windows-amd64.exe": ("windows", "amd64"),
}


def parse_semver(raw: str) -> tuple[int, int, int, str]:
    m = SEMVER_RE.match(raw.strip())
    if not m:
        raise ValueError(f"invalid SemVer version: {raw!r} (expected e.g. v1.0.0 or 1.0.0)")
    return (
        int(m.group("major")),
        int(m.group("minor")),
        int(m.group("patch")),
        m.group("prerelease") or "",
    )


def format_tag(major: int, minor: int, patch: int, pre: str = "") -> str:
    base = f"v{major}.{minor}.{patch}"
    return f"{base}-{pre}" if pre else base


def semver_sort_key(tag: str) -> tuple[int, int, int, int, str]:
    major, minor, patch, pre = parse_semver(tag)
    # Stable release sorts higher than prerelease of same X.Y.Z.
    return (major, minor, patch, 1 if not pre else 0, pre)


def run_git(repo_root: pathlib.Path, args: list[str]) -> str:
    res = subprocess.run(
        ["git", *args],
        cwd=str(repo_root),
        capture_output=True,
        text=True,
        check=True,
    )
    return res.stdout


def list_version_tags(repo_root: pathlib.Path) -> list[str]:
    out = run_git(repo_root, ["tag", "--list", "v*"])
    tags: list[str] = []
    for line in out.splitlines():
        t = line.strip()
        if not t:
            continue
        try:
            parse_semver(t)
            tags.append(t)
        except ValueError:
            continue
    tags.sort(key=semver_sort_key)
    return tags


def detect_bump_from_commits(repo_root: pathlib.Path, from_tag: str) -> str:
    out = run_git(repo_root, ["log", f"{from_tag}..HEAD", "--format=%s%n%b%n===END==="])
    bump = "patch"
    for block in out.split("===END==="):
        lines = [ln.strip() for ln in block.strip().splitlines() if ln.strip()]
        if not lines:
            continue
        subject = lines[0]
        body = "\n".join(lines[1:])
        if "BREAKING CHANGE:" in body or "BREAKING-CHANGE:" in body:
            return "major"
        m = CONV_RE.match(subject)
        if m:
            if m.group("bang"):
                return "major"
            if m.group("type").lower() == "feat":
                bump = "minor"
    return bump


def resolve_next_tag(
    repo_root: pathlib.Path,
    bump: str,
    custom_version: str = "",
    min_initial: str = "v1.0.0",
) -> str:
    if bump == "custom" or custom_version.strip():
        raw = custom_version.strip()
        if not raw:
            raise ValueError("--custom-version is required when --bump=custom")
        major, minor, patch, pre = parse_semver(raw)
        return format_tag(major, minor, patch, pre)

    tags = list_version_tags(repo_root)
    init_major, init_minor, init_patch, init_pre = parse_semver(min_initial)
    init_key = semver_sort_key(min_initial)

    if not tags or semver_sort_key(tags[-1]) < init_key:
        return format_tag(init_major, init_minor, init_patch, init_pre)

    latest = tags[-1]
    major, minor, patch, _ = parse_semver(latest)
    effective_bump = detect_bump_from_commits(repo_root, latest) if bump == "auto" else bump

    if effective_bump == "major":
        return format_tag(major + 1, 0, 0)
    if effective_bump == "minor":
        return format_tag(major, minor + 1, 0)
    if effective_bump == "patch":
        return format_tag(major, minor, patch + 1)
    raise ValueError(f"unsupported bump mode: {bump!r}")


def update_json_file(path: pathlib.Path, mutator) -> None:
    data = json.loads(path.read_text(encoding="utf-8"))
    mutator(data)
    path.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")


def replace_exact_regex(path: pathlib.Path, pattern: str, replacement: str, label: str) -> None:
    text = path.read_text(encoding="utf-8")
    new_text, count = re.subn(pattern, replacement, text, count=1, flags=re.MULTILINE)
    if count != 1:
        raise RuntimeError(f"failed to update {label} in {path} (expected 1 match, found {count})")
    path.write_text(new_text, encoding="utf-8")


def apply_version(repo_root: pathlib.Path, version_no_v: str) -> list[str]:
    changed: list[str] = []

    makefile = repo_root / "Makefile"
    if makefile.exists():
        replace_exact_regex(makefile, r"^VERSION \?= .*$", f"VERSION ?= {version_no_v}", "Makefile VERSION")
        changed.append("Makefile")

    pkg_json = repo_root / "package.json"
    if pkg_json.exists():
        def mutate_pkg(doc: dict) -> None:
            doc["version"] = version_no_v
            opt = doc.get("optionalDependencies")
            if isinstance(opt, dict):
                for key in list(opt.keys()):
                    if key.startswith("@agent-hud/"):
                        opt[key] = version_no_v
        update_json_file(pkg_json, mutate_pkg)
        changed.append("package.json")

    for rel in [
        ".claude-plugin/plugin.json",
        ".antigravity-plugin/plugin.json",
        ".codex-plugin/plugin.json",
    ]:
        p = repo_root / rel
        if p.exists():
            update_json_file(p, lambda d: d.__setitem__("version", version_no_v))
            changed.append(rel)

    sh_script = repo_root / "scripts/ensure-binary.sh"
    if sh_script.exists():
        replace_exact_regex(
            sh_script,
            r'^VERSION="\$\{AGENT_HUD_VERSION:-[^}]+\}"$',
            f'VERSION="${{AGENT_HUD_VERSION:-{version_no_v}}}"',
            "ensure-binary.sh VERSION",
        )
        changed.append("scripts/ensure-binary.sh")

    ps_script = repo_root / "scripts/ensure-binary.ps1"
    if ps_script.exists():
        replace_exact_regex(
            ps_script,
            r'^\$Version = if \(\$env:AGENT_HUD_VERSION\) \{ \$env:AGENT_HUD_VERSION \} else \{ "[^"]+" \}$',
            f'$Version = if ($env:AGENT_HUD_VERSION) {{ $env:AGENT_HUD_VERSION }} else {{ "{version_no_v}" }}',
            "ensure-binary.ps1 Version",
        )
        changed.append("scripts/ensure-binary.ps1")

    cli_root = repo_root / "internal/adapter/inbound/cli/root.go"
    if cli_root.exists():
        replace_exact_regex(
            cli_root,
            r'^var Version = "[^"]+"$',
            f'var Version = "{version_no_v}"',
            "cli/root.go Version",
        )
        changed.append("internal/adapter/inbound/cli/root.go")

    mcp_server = repo_root / "internal/adapter/inbound/mcp/server.go"
    if mcp_server.exists():
        replace_exact_regex(
            mcp_server,
            r'^\t\topts\.Version = "[^"]+"$',
            f'\t\topts.Version = "{version_no_v}"',
            "mcp/server.go default Version",
        )
        changed.append("internal/adapter/inbound/mcp/server.go")

    return changed


def archive_targets_for(version_no_v: str) -> dict[str, tuple[str, str]]:
    return {
        f"agent-hud-v{version_no_v}-darwin-arm64.tar.gz": ("darwin", "arm64"),
        f"agent-hud-v{version_no_v}-darwin-amd64.tar.gz": ("darwin", "amd64"),
        f"agent-hud-v{version_no_v}-linux-arm64.tar.gz": ("linux", "arm64"),
        f"agent-hud-v{version_no_v}-linux-amd64.tar.gz": ("linux", "amd64"),
        f"agent-hud-v{version_no_v}-windows-arm64.zip": ("windows", "arm64"),
        f"agent-hud-v{version_no_v}-windows-amd64.zip": ("windows", "amd64"),
    }


def parse_checksums_file(path: pathlib.Path) -> dict[tuple[str, str], str]:
    digests: dict[tuple[str, str], str] = {}
    for raw_line in path.read_text(encoding="utf-8").splitlines():
        line = raw_line.strip()
        if not line:
            continue
        m = SHA256_LINE_RE.match(line)
        if not m:
            continue
        name = pathlib.PurePosixPath(m.group("name")).name
        if name in BINARY_TARGETS:
            digests[BINARY_TARGETS[name]] = m.group("sha").lower()
    missing = [name for name, target in BINARY_TARGETS.items() if target not in digests]
    if missing:
        raise RuntimeError(f"checksums file {path} missing required platform binaries: {', '.join(missing)}")
    return digests


def parse_archive_checksums_file(
    path: pathlib.Path,
    version_no_v: str,
    required: bool = False,
) -> dict[tuple[str, str], str]:
    targets = archive_targets_for(version_no_v)
    digests: dict[tuple[str, str], str] = {}
    for raw_line in path.read_text(encoding="utf-8").splitlines():
        line = raw_line.strip()
        if not line:
            continue
        m = SHA256_LINE_RE.match(line)
        if not m:
            continue
        name = pathlib.PurePosixPath(m.group("name")).name
        if name in targets:
            digests[targets[name]] = m.group("sha").lower()
    if not digests and not required:
        return {}
    missing = [name for name, target in targets.items() if target not in digests]
    if missing:
        raise RuntimeError(f"checksums file {path} missing required platform archives: {', '.join(missing)}")
    return digests


def _inject_sh_case_block(
    sh_text: str,
    func_name: str,
    comment_line: str,
    new_entries: dict[str, str],
    sh_path: pathlib.Path,
) -> str:
    case_block_re = re.compile(
        rf'({re.escape(func_name)}\(\)\s*\{{\n(?:.*?\n)*?\s*case "\$\{{ver\}}:\$\{{os\}}:\$\{{arch\}}" in\n)'
        rf'(?P<body>.*?)(\n    \*\) echo "" ;;\n  esac)',
        re.DOTALL,
    )
    m_sh = case_block_re.search(sh_text)
    if not m_sh:
        raise RuntimeError(f"could not locate {func_name} case block in {sh_path}")
    existing: dict[str, str] = {}
    for line in m_sh.group("body").splitlines():
        em = re.match(r'^\s*"([^"]+)"\)\s+echo\s+"([0-9a-fA-F]{64})"\s*;;\s*$', line)
        if em:
            existing[em.group(1)] = em.group(2).lower()
    existing.update(new_entries)
    sh_lines = [comment_line]
    for key in sorted(existing.keys()):
        sh_lines.append(f'    "{key}") echo "{existing[key]}" ;;')
    return sh_text[: m_sh.start()] + m_sh.group(1) + "\n".join(sh_lines) + m_sh.group(3) + sh_text[m_sh.end() :]


def _inject_ps_hashtable(
    ps_text: str,
    var_name: str,
    new_entries: dict[str, str],
    ps_path: pathlib.Path,
) -> str:
    ps_block_re = re.compile(rf"(\${re.escape(var_name)} = @\{{)(?P<body>[^}}]*)(\}})", re.DOTALL)
    m_ps = ps_block_re.search(ps_text)
    if not m_ps:
        raise RuntimeError(f"could not locate ${var_name} block in {ps_path}")
    existing: dict[str, str] = {}
    for line in m_ps.group("body").splitlines():
        pm = re.match(r'^\s*"([^"]+)"\s*=\s*"([0-9a-fA-F]{64})"\s*$', line)
        if pm:
            existing[pm.group(1)] = pm.group(2).lower()
    existing.update(new_entries)
    ps_entries = "\n" + "\n".join(f'    "{k}" = "{existing[k]}"' for k in sorted(existing.keys())) + "\n"
    return ps_text[: m_ps.start()] + m_ps.group(1) + ps_entries + m_ps.group(3) + ps_text[m_ps.end() :]


def embed_checksums(
    repo_root: pathlib.Path,
    version_no_v: str,
    checksums_path: pathlib.Path,
    require_archives: bool = False,
) -> None:
    digests = parse_checksums_file(checksums_path)
    archive_digests = parse_archive_checksums_file(checksums_path, version_no_v, required=require_archives)

    posix_targets = [("darwin", "arm64"), ("darwin", "amd64"), ("linux", "arm64"), ("linux", "amd64")]

    # 1. Inject POSIX (darwin/linux) digests into scripts/ensure-binary.sh
    sh_path = repo_root / "scripts/ensure-binary.sh"
    sh_text = sh_path.read_text(encoding="utf-8")
    sh_text = _inject_sh_case_block(
        sh_text,
        "lookup_builtin_sha256",
        "    # Release builds populate exact 64-hex SHA-256 digests here before publishing tags.",
        {f"{version_no_v}:{os_name}:{arch}": digests[(os_name, arch)] for os_name, arch in posix_targets},
        sh_path,
    )
    if archive_digests:
        sh_text = _inject_sh_case_block(
            sh_text,
            "lookup_builtin_archive_sha256",
            "    # Release builds populate exact 64-hex archive SHA-256 digests here before publishing tags.",
            {f"{version_no_v}:{os_name}:{arch}": archive_digests[(os_name, arch)] for os_name, arch in posix_targets},
            sh_path,
        )
    sh_path.write_text(sh_text, encoding="utf-8")

    # 2. Inject Windows digests into scripts/ensure-binary.ps1
    ps_path = repo_root / "scripts/ensure-binary.ps1"
    ps_text = ps_path.read_text(encoding="utf-8")
    ps_text = _inject_ps_hashtable(
        ps_text,
        "BuiltinChecksums",
        {f"{version_no_v}:windows:{arch}": digests[("windows", arch)] for arch in ("arm64", "amd64")},
        ps_path,
    )
    if archive_digests:
        ps_text = _inject_ps_hashtable(
            ps_text,
            "BuiltinArchiveChecksums",
            {f"{version_no_v}:windows:{arch}": archive_digests[("windows", arch)] for arch in ("arm64", "amd64")},
            ps_path,
        )
    ps_path.write_text(ps_text, encoding="utf-8")


def verify_manifest_sync(repo_root: pathlib.Path) -> str:
    versions: dict[str, str] = {}

    mk = (repo_root / "Makefile").read_text(encoding="utf-8")
    m_mk = re.search(r"^VERSION \?= (\S+)$", mk, re.MULTILINE)
    if not m_mk:
        raise RuntimeError("Makefile missing VERSION ?=")
    versions["Makefile"] = m_mk.group(1)

    pkg = json.loads((repo_root / "package.json").read_text(encoding="utf-8"))
    versions["package.json"] = str(pkg.get("version", ""))
    for k, v in (pkg.get("optionalDependencies") or {}).items():
        if k.startswith("@agent-hud/"):
            versions[f"package.json:{k}"] = str(v)

    for rel in [
        ".claude-plugin/plugin.json",
        ".antigravity-plugin/plugin.json",
        ".codex-plugin/plugin.json",
    ]:
        doc = json.loads((repo_root / rel).read_text(encoding="utf-8"))
        versions[rel] = str(doc.get("version", ""))

    sh = (repo_root / "scripts/ensure-binary.sh").read_text(encoding="utf-8")
    m_sh = re.search(r'^VERSION="\$\{AGENT_HUD_VERSION:-([^}]+)\}"$', sh, re.MULTILINE)
    if not m_sh:
        raise RuntimeError("scripts/ensure-binary.sh missing default VERSION")
    versions["scripts/ensure-binary.sh"] = m_sh.group(1)

    ps = (repo_root / "scripts/ensure-binary.ps1").read_text(encoding="utf-8")
    m_ps = re.search(
        r'^\$Version = if \(\$env:AGENT_HUD_VERSION\) \{ \$env:AGENT_HUD_VERSION \} else \{ "([^"]+)" \}$',
        ps,
        re.MULTILINE,
    )
    if not m_ps:
        raise RuntimeError("scripts/ensure-binary.ps1 missing default $Version")
    versions["scripts/ensure-binary.ps1"] = m_ps.group(1)

    cli_root_rel = "internal/adapter/inbound/cli/root.go"
    cli_root = repo_root / cli_root_rel
    if not cli_root.exists():
        raise RuntimeError(f"missing {cli_root_rel}")
    m_cli = re.search(r'^var Version = "([^"]+)"$', cli_root.read_text(encoding="utf-8"), re.MULTILINE)
    if not m_cli:
        raise RuntimeError(f"{cli_root_rel} missing default Version")
    versions[cli_root_rel] = m_cli.group(1)

    mcp_srv_rel = "internal/adapter/inbound/mcp/server.go"
    mcp_srv = repo_root / mcp_srv_rel
    if not mcp_srv.exists():
        raise RuntimeError(f"missing {mcp_srv_rel}")
    m_mcp = re.search(r'^\t\topts\.Version = "([^"]+)"$', mcp_srv.read_text(encoding="utf-8"), re.MULTILINE)
    if not m_mcp:
        raise RuntimeError(f"{mcp_srv_rel} missing default opts.Version")
    versions[mcp_srv_rel] = m_mcp.group(1)

    unique = set(versions.values())
    if len(unique) != 1:
        details = "\n".join(f"  {k}: {v}" for k, v in sorted(versions.items()))
        raise RuntimeError(f"version mismatch across manifests:\n{details}")
    return next(iter(unique))


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Resolve, sync, and verify agent-hud release versions.")
    parser.add_argument("--repo-root", default=".", help="Path to git repository root")
    parser.add_argument(
        "--bump",
        choices=["auto", "patch", "minor", "major", "custom"],
        default="auto",
        help="Version bump strategy (auto starts at v1.0.0 when no >=v1.0.0 tag exists)",
    )
    parser.add_argument("--custom-version", default="", help="Explicit target version (e.g. v1.0.0)")
    parser.add_argument("--min-initial", default="v1.0.0", help="Minimum initial release tag (default: v1.0.0)")
    parser.add_argument("--print-next", action="store_true", help="Print resolved next tag (e.g. v1.0.0) and exit")
    parser.add_argument("--check-unused", action="store_true", help="Fail if resolved tag already exists in git")
    parser.add_argument("--apply", default="", help="Apply this version (e.g. v1.0.0 or 1.0.0) to all manifests")
    parser.add_argument("--embed-checksums", default="", help="Path to dist/checksums.txt to inject into ensure-binary scripts")
    parser.add_argument(
        "--require-archive-checksums",
        action="store_true",
        help="Fail if dist/checksums.txt is missing any of the 6 platform .tar.gz/.zip archive checksums",
    )
    parser.add_argument("--verify-sync", action="store_true", help="Verify all release manifests share the same version")
    args = parser.parse_args(argv)

    repo_root = pathlib.Path(args.repo_root).resolve()

    if args.verify_sync:
        ver = verify_manifest_sync(repo_root)
        print(f"Manifests synchronized at version {ver}")
        return 0

    if args.print_next:
        tag = resolve_next_tag(repo_root, args.bump, args.custom_version, args.min_initial)
        if args.check_unused and tag in set(list_version_tags(repo_root)):
            print(f"error: git tag {tag} already exists", file=sys.stderr)
            return 1
        print(tag)
        return 0

    if args.apply:
        major, minor, patch, pre = parse_semver(args.apply)
        version_no_v = format_tag(major, minor, patch, pre).lstrip("v")
        changed = apply_version(repo_root, version_no_v)
        if args.embed_checksums:
            embed_checksums(
                repo_root,
                version_no_v,
                pathlib.Path(args.embed_checksums),
                require_archives=args.require_archive_checksums,
            )
        print(f"Updated version to {version_no_v} across {len(changed)} files")
        return 0

    if args.embed_checksums:
        ver = verify_manifest_sync(repo_root)
        embed_checksums(
            repo_root,
            ver,
            pathlib.Path(args.embed_checksums),
            require_archives=args.require_archive_checksums,
        )
        print(f"Embedded 6-platform SHA-256 checksums for version {ver}")
        return 0

    parser.print_help()
    return 2


if __name__ == "__main__":
    raise SystemExit(main())
