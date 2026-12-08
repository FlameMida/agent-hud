#!/usr/bin/env python3
"""Unit tests for scripts/bump-version.py and scripts/generate-changelog.py."""

from __future__ import annotations

import json
import pathlib
import subprocess
import sys
import tempfile
import unittest

REPO_ROOT = pathlib.Path(__file__).resolve().parent.parent
BUMP_SCRIPT = REPO_ROOT / "scripts/bump-version.py"
CHANGELOG_SCRIPT = REPO_ROOT / "scripts/generate-changelog.py"


def git(cwd: pathlib.Path, *args: str) -> str:
    res = subprocess.run(
        ["git", *args],
        cwd=str(cwd),
        capture_output=True,
        text=True,
        check=True,
    )
    return res.stdout.strip()


def init_temp_repo(base: pathlib.Path) -> pathlib.Path:
    git(base, "init", "-b", "main")
    git(base, "config", "user.name", "Release Bot")
    git(base, "config", "user.email", "bot@example.com")
    # Seed minimal release-managed files mirroring agent-hud layout.
    (base / "Makefile").write_text("VERSION ?= 0.1.0\n", encoding="utf-8")
    (base / "package.json").write_text(
        json.dumps(
            {
                "name": "agent-hud",
                "version": "0.1.0",
                "optionalDependencies": {
                    "@agent-hud/darwin-arm64": "0.1.0",
                    "@agent-hud/linux-x64": "0.1.0",
                },
            },
            indent=2,
        )
        + "\n",
        encoding="utf-8",
    )
    for rel in [
        ".claude-plugin/plugin.json",
        ".antigravity-plugin/plugin.json",
        ".codex-plugin/plugin.json",
    ]:
        p = base / rel
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(json.dumps({"name": "agent-hud", "version": "0.1.0"}, indent=2) + "\n", encoding="utf-8")

    (base / "scripts").mkdir(parents=True, exist_ok=True)
    (base / "scripts/ensure-binary.sh").write_text(
        (REPO_ROOT / "scripts/ensure-binary.sh").read_text(encoding="utf-8"),
        encoding="utf-8",
    )
    (base / "scripts/ensure-binary.ps1").write_text(
        (REPO_ROOT / "scripts/ensure-binary.ps1").read_text(encoding="utf-8"),
        encoding="utf-8",
    )
    (base / "internal/adapter/inbound/cli").mkdir(parents=True, exist_ok=True)
    (base / "internal/adapter/inbound/cli/root.go").write_text(
        'package cli\n\nvar Version = "0.1.0-dev"\n',
        encoding="utf-8",
    )
    (base / "internal/adapter/inbound/mcp").mkdir(parents=True, exist_ok=True)
    (base / "internal/adapter/inbound/mcp/server.go").write_text(
        'package mcp\n\nfunc f() {\n\tif true {\n\t\topts.Version = "0.1.0"\n\t}\n}\n',
        encoding="utf-8",
    )
    git(base, "add", ".")
    git(base, "commit", "-m", "feat(core): initial multi-host HUD engine")
    return base


class ReleaseScriptsTest(unittest.TestCase):
    def test_initial_release_starts_at_v1_0_0_and_auto_bumps_semver(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            repo = init_temp_repo(pathlib.Path(td))

            # 1. No existing tags -> auto starts at v1.0.0!
            out = subprocess.check_output(
                [sys.executable, str(BUMP_SCRIPT), "--repo-root", str(repo), "--bump", "auto", "--print-next"],
                text=True,
            ).strip()
            self.assertEqual(out, "v1.0.0")

            # Even if an old v0.9.0 tag exists, min-initial v1.0.0 starts release line at v1.0.0.
            git(repo, "tag", "v0.9.0")
            out = subprocess.check_output(
                [sys.executable, str(BUMP_SCRIPT), "--repo-root", str(repo), "--bump", "auto", "--print-next"],
                text=True,
            ).strip()
            self.assertEqual(out, "v1.0.0")

            # 2. Tag v1.0.0, add fix commit -> auto bumps to v1.0.1.
            git(repo, "tag", "v1.0.0")
            (repo / "fix.txt").write_text("fix\n", encoding="utf-8")
            git(repo, "add", "fix.txt")
            git(repo, "commit", "-m", "fix(pi): avoid startup row flicker")
            out = subprocess.check_output(
                [sys.executable, str(BUMP_SCRIPT), "--repo-root", str(repo), "--bump", "auto", "--print-next"],
                text=True,
            ).strip()
            self.assertEqual(out, "v1.0.1")

            # 3. Add feat commit -> auto bumps to v1.1.0.
            (repo / "feat.txt").write_text("feat\n", encoding="utf-8")
            git(repo, "add", "feat.txt")
            git(repo, "commit", "-m", "feat(tui): add live motion preview")
            out = subprocess.check_output(
                [sys.executable, str(BUMP_SCRIPT), "--repo-root", str(repo), "--bump", "auto", "--print-next"],
                text=True,
            ).strip()
            self.assertEqual(out, "v1.1.0")

            # 4. Add breaking commit -> auto bumps to v2.0.0.
            (repo / "break.txt").write_text("break\n", encoding="utf-8")
            git(repo, "add", "break.txt")
            git(repo, "commit", "-m", "feat(config)!: drop legacy v0 schema")
            out = subprocess.check_output(
                [sys.executable, str(BUMP_SCRIPT), "--repo-root", str(repo), "--bump", "auto", "--print-next"],
                text=True,
            ).strip()
            self.assertEqual(out, "v2.0.0")

            # 5. --check-unused rejects already-tagged custom version.
            proc = subprocess.run(
                [
                    sys.executable,
                    str(BUMP_SCRIPT),
                    "--repo-root",
                    str(repo),
                    "--bump",
                    "custom",
                    "--custom-version",
                    "v1.0.0",
                    "--print-next",
                    "--check-unused",
                ],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(proc.returncode, 0)

    def test_apply_version_and_embed_checksums_and_verify_sync(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            repo = init_temp_repo(pathlib.Path(td))
            checksums = repo / "checksums.txt"
            checksums.write_text(
                "\n".join(
                    [
                        f"{'1' * 64}  agent-hud-darwin-arm64",
                        f"{'2' * 64}  agent-hud-darwin-amd64",
                        f"{'3' * 64}  agent-hud-linux-arm64",
                        f"{'4' * 64}  agent-hud-linux-amd64",
                        f"{'5' * 64}  agent-hud-windows-arm64.exe",
                        f"{'6' * 64}  agent-hud-windows-amd64.exe",
                    ]
                )
                + "\n",
                encoding="utf-8",
            )

            subprocess.check_call(
                [
                    sys.executable,
                    str(BUMP_SCRIPT),
                    "--repo-root",
                    str(repo),
                    "--apply",
                    "v1.0.0",
                    "--embed-checksums",
                    str(checksums),
                ]
            )

            # Verify all manifests agree on 1.0.0
            sync_out = subprocess.check_output(
                [sys.executable, str(BUMP_SCRIPT), "--repo-root", str(repo), "--verify-sync"],
                text=True,
            )
            self.assertIn("1.0.0", sync_out)

            # Verify POSIX script syntax & embedded checksums
            sh_text = (repo / "scripts/ensure-binary.sh").read_text(encoding="utf-8")
            self.assertIn(f'"1.0.0:darwin:arm64") echo "{"1" * 64}" ;;', sh_text)
            self.assertIn(f'"1.0.0:linux:amd64") echo "{"4" * 64}" ;;', sh_text)
            subprocess.check_call(["sh", "-n", str(repo / "scripts/ensure-binary.sh")])

            # Verify Windows PowerShell script embedded checksums
            ps_text = (repo / "scripts/ensure-binary.ps1").read_text(encoding="utf-8")
            self.assertIn(f'"1.0.0:windows:arm64" = "{"5" * 64}"', ps_text)
            self.assertIn(f'"1.0.0:windows:amd64" = "{"6" * 64}"', ps_text)

            # Verify Go Version strings updated
            self.assertIn('var Version = "1.0.0"', (repo / "internal/adapter/inbound/cli/root.go").read_text(encoding="utf-8"))
            self.assertIn('opts.Version = "1.0.0"', (repo / "internal/adapter/inbound/mcp/server.go").read_text(encoding="utf-8"))

    def test_embed_archive_checksums_and_require_flag(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            repo = init_temp_repo(pathlib.Path(td))
            checksums = repo / "checksums.txt"
            checksums.write_text(
                "\n".join(
                    [
                        f"{'1' * 64}  agent-hud-darwin-arm64",
                        f"{'2' * 64}  agent-hud-darwin-amd64",
                        f"{'3' * 64}  agent-hud-linux-arm64",
                        f"{'4' * 64}  agent-hud-linux-amd64",
                        f"{'5' * 64}  agent-hud-windows-arm64.exe",
                        f"{'6' * 64}  agent-hud-windows-amd64.exe",
                        f"{'a' * 64}  agent-hud-v1.0.0-darwin-arm64.tar.gz",
                        f"{'b' * 64}  agent-hud-v1.0.0-darwin-amd64.tar.gz",
                        f"{'c' * 64}  agent-hud-v1.0.0-linux-arm64.tar.gz",
                        f"{'d' * 64}  agent-hud-v1.0.0-linux-amd64.tar.gz",
                        f"{'e' * 64}  agent-hud-v1.0.0-windows-arm64.zip",
                        f"{'f' * 64}  agent-hud-v1.0.0-windows-amd64.zip",
                    ]
                )
                + "\n",
                encoding="utf-8",
            )

            subprocess.check_call(
                [
                    sys.executable,
                    str(BUMP_SCRIPT),
                    "--repo-root",
                    str(repo),
                    "--apply",
                    "v1.0.0",
                    "--embed-checksums",
                    str(checksums),
                    "--require-archive-checksums",
                ]
            )

            sh_text = (repo / "scripts/ensure-binary.sh").read_text(encoding="utf-8")
            self.assertIn(f'"1.0.0:darwin:arm64") echo "{"a" * 64}" ;;', sh_text)
            self.assertIn(f'"1.0.0:linux:amd64") echo "{"d" * 64}" ;;', sh_text)
            subprocess.check_call(["sh", "-n", str(repo / "scripts/ensure-binary.sh")])

            ps_text = (repo / "scripts/ensure-binary.ps1").read_text(encoding="utf-8")
            self.assertIn(f'"1.0.0:windows:arm64" = "{"e" * 64}"', ps_text)
            self.assertIn(f'"1.0.0:windows:amd64" = "{"f" * 64}"', ps_text)

            # Missing archive entries must fail when --require-archive-checksums is set.
            raw_only = repo / "checksums-raw-only.txt"
            raw_only.write_text(
                "\n".join(
                    [
                        f"{'1' * 64}  agent-hud-darwin-arm64",
                        f"{'2' * 64}  agent-hud-darwin-amd64",
                        f"{'3' * 64}  agent-hud-linux-arm64",
                        f"{'4' * 64}  agent-hud-linux-amd64",
                        f"{'5' * 64}  agent-hud-windows-arm64.exe",
                        f"{'6' * 64}  agent-hud-windows-amd64.exe",
                    ]
                )
                + "\n",
                encoding="utf-8",
            )
            proc = subprocess.run(
                [
                    sys.executable,
                    str(BUMP_SCRIPT),
                    "--repo-root",
                    str(repo),
                    "--apply",
                    "v1.0.0",
                    "--embed-checksums",
                    str(raw_only),
                    "--require-archive-checksums",
                ],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(proc.returncode, 0)

    def test_generate_changelog_groups_commits_and_is_idempotent(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            repo = init_temp_repo(pathlib.Path(td))
            for fname, msg in [
                ("p.txt", "perf(uitree): direct jsontext encoding (-31% latency)"),
                ("b.txt", "fix(pi): atomic multi-row first paint (#14)"),
                ("c.txt", "ci(release): add automated v1.0.0 pipeline"),
                ("d.txt", "docs(readme): add 5-language visual showcase"),
                ("n.txt", "chore(release): v1.0.0"),
            ]:
                (repo / fname).write_text(msg + "\n", encoding="utf-8")
                git(repo, "add", fname)
                git(repo, "commit", "-m", msg)

            chk = repo / "checksums.txt"
            chk.write_text(f"{'a' * 64}  agent-hud-darwin-arm64\n", encoding="utf-8")
            notes = repo / "dist/release-notes.md"
            changelog = repo / "CHANGELOG.md"

            cmd = [
                sys.executable,
                str(CHANGELOG_SCRIPT),
                "--repo-root",
                str(repo),
                "--version",
                "v1.0.0",
                "--date",
                "2026-12-08",
                "--repo-url",
                "https://github.com/FlameMida/agent-hud",
                "--checksums",
                str(chk),
                "--notes-out",
                str(notes),
                "--update-changelog",
                str(changelog),
            ]
            subprocess.check_call(cmd)

            notes_text = notes.read_text(encoding="utf-8")
            self.assertIn("## Agent HUD v1.0.0", notes_text)
            self.assertIn("### Features", notes_text)
            self.assertIn("### Performance", notes_text)
            self.assertIn("### Bug Fixes", notes_text)
            self.assertIn("[#14](https://github.com/FlameMida/agent-hud/pull/14)", notes_text)
            self.assertIn("### CI & Release", notes_text)
            self.assertIn("### Documentation", notes_text)
            self.assertNotIn("chore(release)", notes_text)
            self.assertIn("Verification & Checksums (SHA-256)", notes_text)
            self.assertIn("a" * 64, notes_text)

            # Running a second time for the same version must NOT duplicate the heading!
            subprocess.check_call(cmd)
            cl_text = changelog.read_text(encoding="utf-8")
            self.assertEqual(cl_text.count("## [v1.0.0]"), 1)
            self.assertIn("## [Unreleased]", cl_text)


if __name__ == "__main__":
    unittest.main()
