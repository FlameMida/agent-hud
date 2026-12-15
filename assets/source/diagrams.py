"""Localized graphics, from the same module and transport lists as the other assets."""

from brand import HOSTS, cover
from graphics import Sheet, disk, group, keycap, line, mark, measure, rect
from modules import icon

# Left and right slots mirror internal/domain/config/presets.go.
BASE = "status model context project git"
PRESETS = {
    "full": [
        (BASE, "duration cost"),
        ("quota cache tokens", "speed"),
        ("tools agents tasks mcp", "environment session"),
    ],
    "compact": [(BASE, "cost duration"), ("quota tools agents tasks", "")],
    "minimal": [(BASE, "quota cost")],
    "zen": [("status model context", "")],
}


def section(loc, index, title, desc):
    sheet = Sheet(1200, 84, f"{index:02} · {title}", desc, loc)

    def draw(t):
        s = rect(0, 0, 1200, 84, t.tile, 22)
        s += keycap(20, 14, 59, 56, "#6943D5", "#4A2CAC", 13)
        s += sheet.text(49.5, 50, f"{index:02}", 25, "#FFFFFF", "word", -0.8, "center")
        s += sheet.text(103, 52, title, 27, t.ink, loc, limit=770)
        for j, (col, r) in enumerate([(t.purple, 7), (t.accent, 7), (t.orange, 11)]):
            s += rect(1087 + j * 30, 31, 22, 22, col, r)
        return s

    return sheet.adaptive(draw)


def titlebar(sheet, t, label):
    s = rect(0, 0, sheet.w, sheet.h, t.paper, 26)
    s += mark(34, 26, 38, t)
    s += sheet.text(89, 56, label, 30, t.ink, sheet.locale, limit=710)
    return s


def presets(loc, l):
    rows = " · ".join(
        name
        + "  "
        + " / ".join(
            left + ("  |  " + right if right else "") for left, right in layout
        )
        for name, layout in PRESETS.items()
    )
    desc = " · ".join(
        [l["layout"], rows, l["narrow"], l["hide_full"], l["hide_compact"]]
    )
    sheet = Sheet(1200, 668, l["presets"], desc, loc)
    tx = sheet.text

    def draw(t):
        s = titlebar(sheet, t, l["presets"])
        s += tx(1165, 53, l["layout"], 18, t.muted, loc, anchor="end")
        s += tx(234, 100, l["left"], 16.5, t.muted, loc)
        s += tx(1144, 100, l["right"], 16.5, t.muted, loc, anchor="end")
        y = 113
        for name, layout in PRESETS.items():
            h = 49 * len(layout) + 19
            tile = keycap(31, y, 1138, h, t.panel, t.line, 18)
            tile += rect(49, y + 12, 141, h - 28, t.tile, 11)
            tile += tx(
                119.5, y + h / 2 + 4, name, 22, t.purple, "code", -0.55, "center"
            )
            for r, (left, right) in enumerate(layout):
                cy = y + 32 + 49 * r
                if r:
                    tile += line(f"M207 {cy - 24.5}H1148", t.line, 1)
                tile += tx(
                    215, cy + 6, str(r + 1), 16.5, t.muted, "code", anchor="center"
                )
                for side, mods in (("left", left.split()), ("right", right.split())):
                    if not mods:
                        continue
                    widths = [measure(mod, 17.5, "code", -0.5) + 44 for mod in mods]
                    x = (
                        235
                        if side == "left"
                        else 1146 - sum(widths) - 7 * (len(mods) - 1)
                    )
                    for mod, w in zip(mods, widths):
                        tile += rect(x, cy - 16.5, w, 33, t.paper, 9)
                        tile += icon(mod, x + 8, cy - 10, 20, t)
                        tile += tx(x + 33, cy + 6, mod, 17.5, t.ink, "code", -0.5)
                        x += w + 7
            s += group(tile, name)
            y += h + 12
        s += line(
            "M37 618H64M37 618L43 612M37 618L43 624M64 618L58 612M64 618L58 624",
            t.purple,
            2.4,
        )
        s += tx(79, 624, l["narrow"], 18, t.ink, loc, limit=199)
        s += tx(305, 610, l["hide_full"], 17.2, t.muted, loc, limit=827)
        s += tx(305, 636, l["hide_compact"], 17.2, t.muted, loc, limit=827)
        return s

    return sheet.adaptive(draw)


def architecture(loc, l):
    adapters = " · ".join(f"{n} ({p})" for n, p in HOSTS)
    stages = [
        ("CanonicalState", "code"),
        (l["collectors"], loc),
        ("2D LayoutIR", "code"),
        (l["emitters"], loc),
    ]
    desc = (
        f"{l['adapters']} · {adapters} · {l['custom']} → "
        + " → ".join(s for s, f in stages)
        + " → ANSI Truecolor / Codex UiTree JSON · agent-hud config · agent-hud -p · CGO_ENABLED=0"
    )
    sheet = Sheet(1200, 610, l["architecture"], desc, loc)
    tx = sheet.text

    def draw(t):
        s = titlebar(sheet, t, l["architecture"])
        s += tx(1165, 55, "agent-hud", 28, t.ink, "word", -1.1, "end", stroke=0.45)
        # The purple console is the common pipeline shared by all host adapters.
        for x, w, label, feature in [
            (31, 384, l["adapters"], "mcp"),
            (464, 304, l["core"], "context"),
            (817, 352, l["output"], "environment"),
        ]:
            center = x == 464
            s += keycap(
                x,
                96,
                w,
                376,
                "#5937B6" if center else t.panel,
                "#3F258B" if center else t.line,
                21,
            )
            if center:
                s += rect(x + 24, 119, 28, 24, "#D5C6FF", 6)
                for i, h in enumerate([8, 15, 11]):
                    s += rect(x + 29 + 7 * i, 139 - h, 4, h, "#5133A5", 2)
            else:
                s += icon(feature, x + 22, 117, 28, t)
            s += tx(
                x + 64,
                139,
                label,
                23,
                "#FEFCFF" if center else t.ink,
                loc,
                limit=w - 85,
            )
            s += line(
                f"M{x + 22} 164H{x + w - 22}", "#805FCC" if center else t.line, 1.4
            )
        for x in (426, 779):
            s += line(f"M{x} 282h26m-8-8 8 8-8 8", t.purple, 3.4)
        entries = list(HOSTS) + [(l["custom"], "")]
        step = min(55, 268 / len(entries))
        for i, (host, mode) in enumerate(entries):
            y = 203 + i * step
            if mode:
                s += disk(59, y, 5.1, t.accent)
                s += tx(77, y + 6, host, 18.8, t.ink, "bold", -0.35, limit=151)
                s += tx(391, y + 6, mode, 15.6, t.muted, "code", -0.4, "end", limit=152)
            else:
                s += line(f"M53 {y}h12M59 {y - 6}v12", t.purple, 2.7)
                s += tx(77, y + 6, host, 18, t.purple, loc, limit=292)
        for i, (stage, face) in enumerate(stages):
            y = 183 + 69 * i
            s += rect(482, y, 268, 46, "#FFFFFF", 12)
            s += tx(616, y + 30, stage, 19, "#302152", face, -0.2, "center", limit=244)
            if i < 3:
                s += line(f"M616 {y + 50}v13m-5-5 5 5 5-5", "#E6DCFE", 2.2)
        # Both outputs use the same example reading.
        for i, label in enumerate(("ANSI Truecolor", "Codex UiTree JSON")):
            y = 183 + 137 * i
            s += rect(837, y, 312, 117, t.tile, 14)
            s += tx(857, y + 34, label, 19.7, t.ink, "code", -0.3)
            s += rect(854, y + 51, 278, 49, "#231B40", 9)
            if not i:
                s += tx(869, y + 81, "ctx", 18, "#AEFFE3", "code")
                for j in range(12):
                    s += rect(
                        922 + 11 * j,
                        y + 67,
                        8,
                        17,
                        "#96F8D6" if j < 5 else "#554A74",
                        2,
                    )
                s += tx(1116, y + 81, "42%", 18, "#AEFFE3", "code", anchor="end")
            else:
                s += tx(
                    868,
                    y + 81,
                    '"children": ["ctx 42%"]',
                    17,
                    "#DED1FF",
                    "code",
                    0,
                    limit=249,
                )
        for x, command, name in [
            (33, "agent-hud config", "tools"),
            (423, "agent-hud -p", "session"),
            (827, "CGO_ENABLED=0", "memory"),
        ]:
            s += icon(name, x + 11, 515, 28, t)
            s += tx(x + 55, 537, command, 20, t.ink, "code", -0.3)
        s += line("M35 566H1165", t.line, 1.35)
        for i, f in enumerate(l["features"]):
            s += disk(57 + 392 * i, 585, 4.2, t.orange)
            s += tx(73 + 392 * i, 591, f, 16.3, t.muted, loc, limit=327)
        return s

    return sheet.adaptive(draw)


def export_readme(root, locales):
    for locale, l in locales.items():
        folder = root / locale
        folder.mkdir(parents=True, exist_ok=True)
        (folder / "hero.svg").write_text(cover(locale, l))
        (folder / "architecture.svg").write_text(architecture(locale, l))
        (folder / "presets.svg").write_text(presets(locale, l))
        for i, labels in enumerate(l["sections"], 1):
            (folder / f"section-{i:02}.svg").write_text(section(locale, i, *labels))
