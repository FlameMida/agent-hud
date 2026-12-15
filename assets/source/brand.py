"""Desk Console brand assets and adaptive hero artwork."""

from graphics import (
    LIGHT,
    THEMES,
    Sheet,
    backdrop,
    disk,
    group,
    keycap,
    line,
    mark,
    measure,
    render,
)

# Names are examples in the wordmark area. The adapter diagram uses the same source.
HOSTS = (
    ("Claude Code", "stdin / stdout"),
    ("Antigravity CLI", "stdin / stdout"),
    ("Pi", "Socket daemon"),
    ("Codex CLI", "MCP · v0.174+"),
)


def save_pair(stem, svg, zoom=1):
    stem.parent.mkdir(parents=True, exist_ok=True)
    stem.with_suffix(".svg").write_text(svg)
    stem.with_suffix(".png").write_bytes(render(svg, zoom))


def export_logo(folder):
    folder.mkdir(parents=True, exist_ok=True)
    for t in THEMES:
        label = f"agent-hud · Desk Console on {t.name}"
        sheet = Sheet(
            64, 64, label, "Three keys, a terminal prompt and an orange dial."
        )
        (folder / f"logo-{t.name}.svg").write_text(sheet.svg(mark(2, 2, 60, t)))
        sheet = Sheet(720, 134, "agent-hud", label)
        body = mark(7, 15, 104, t) + sheet.text(
            137, 103, "agent-hud", 124, t.ink, "word", -6.1, width=576, stroke=2.6
        )
        save_pair(folder / f"lockup-on-{t.name}", sheet.svg(body), 2)
    for name, color in [("mark-mono", "currentColor"), ("mark-reversed", "#FFFFFF")]:
        sheet = Sheet(64, 64, "agent-hud", "Desk Console · " + name)
        (folder / f"{name}.svg").write_text(
            sheet.svg(mark(2, 2, 60, LIGHT, mono=color))
        )
    for size in (16, 32, 64, 128, 512):
        sheet = Sheet(size, size, "agent-hud", "Desk Console app icon")
        svg = sheet.svg(mark(0, 0, size, LIGHT, small=size <= 32))
        if size == 16:
            (folder / "icon-small.svg").write_text(svg)
        name = "logo-512" if size == 512 else f"icon-{size}"
        (folder / f"{name}.png").write_bytes(render(svg))


def host_names(sheet, t, x, baseline):
    names = [h[0] for h in HOSTS]
    while (
        len(names) > 1 and sum(measure(s, 19.1, "bold", -0.5) + 32 for s in names) > 547
    ):
        names.pop()
    body = ""
    for i, name in enumerate(names):
        if i:
            body += disk(x, baseline - 7, 2.6, t.accent)
            x += 16
        body += sheet.text(x, baseline, name, 19.1, t.muted, "bold", -0.5)
        x += measure(name, 19.1, "bold", -0.5) + 16
    for j in range(3):
        body += disk(x + 8 * j, baseline - 7, 2.5, t.purple)
    return group(body, "Supported agents and extensions")


def cover(locale, labels, theme=None):
    social = theme is not None
    w, h = (1280, 640) if social else (1200, 480)
    title = "agent-hud · Desk Console"
    description = (
        labels["tagline"]
        + " "
        + " · ".join(h[0] for h in HOSTS)
        + " … · "
        + " · ".join(labels["features"])
    )
    sheet = Sheet(w, h, title, description, locale)

    def draw(t):
        top = 32 if social else 0
        art = backdrop("console", t.name, w, h)
        art += mark(58, 64 + top, 56, t)
        art += sheet.text(130, 87 + top, "MODULAR", 16.5, t.muted, "heavy", 0.54)
        art += sheet.text(130, 108 + top, "STATUSLINE", 16.5, t.muted, "heavy", 0.54)
        art += sheet.text(
            51, 248 + top, "agent-hud", 116, t.ink, "word", -5.7, width=513, stroke=2.5
        )
        art += sheet.text(
            58, 320 + top, labels["tagline"], 26, t.ink, locale, limit=524
        )
        art += host_names(sheet, t, 58, 400 + top)
        if social:
            art += line("M58 522H1220", t.accent, 1.4)
            x = 58
            for i, feature in enumerate(labels["features"]):
                if i:
                    art += disk(x - 13, 577, 2.6, t.accent)
                face = locale
                art += sheet.text(x, 584, feature, 19.2, t.muted, face)
                x += measure(feature, 19.2, "bold" if locale == "en" else face) + 26
            art += keycap(954, 550, 266, 60, "#35275C", "#1F1738", 16)
            art += sheet.text(975, 586, "$ ", 20, "#FFAB79", "code")
            art += sheet.text(999, 586, "agent-hud setup", 20, "#FAF7FF", "code")
        return art

    return sheet.svg(draw(theme)) if social else sheet.adaptive(draw)


def full_stack(t):
    sheet = Sheet(
        1200,
        720,
        "agent-hud · Full preset",
        "Three rows of the full preset showing example context usage, quota and tools.",
    )
    body = backdrop("stack", t.name, 1200, 720)
    x = 829
    body += mark(x, 74, 46, t)
    body += sheet.text(x + 63, 110, "agent-hud", 42, t.ink, "word", -1.9, stroke=0.8)
    body += sheet.text(x, 196, "Full preset", 44, t.ink, "word", -1.4)
    items = [
        ("Context", "ctx 42%"),
        ("Quota", "5h 62%   /   7d 75%"),
        ("Tools", "Bash · Read · MCP"),
    ]
    for i, (label, detail) in enumerate(items):
        y = 247 + 108 * i
        top = ("#7043DF", "#C7B9FF", "#FF9656")[i]
        base = ("#4F2EAA", "#9182CD", "#D76630")[i]
        body += keycap(x, y, 53, 54, top, base, 12)
        body += sheet.text(
            x + 26.5,
            y + 32,
            f"{i + 1:02}",
            21,
            "#FFFFFF" if not i else "#302152",
            "word",
            -0.3,
            "center",
        )
        body += sheet.text(x + 72, y + 21, label, 25, t.ink, "bold", -0.5)
        body += sheet.text(x + 72, y + 51, detail, 18.4, t.muted, "code", -0.3)
    body += line(f"M{x} 581H1150", t.accent, 1.2)
    body += sheet.text(
        x, 629, "$ agent-hud preview --preset full", 17, t.ink, "code", -0.25, limit=338
    )
    return sheet.svg(body)


def export_brand(root, locales):
    export_logo(root / "logo")
    for t in THEMES:
        for loc, suffix in (("en", ""), ("zh-CN", "-zh-CN")):
            save_pair(
                root / "social" / f"social-preview{suffix}-{t.name}",
                cover(loc, locales[loc], t),
            )
        save_pair(root / "illustrations" / f"full-stack-{t.name}", full_stack(t))
