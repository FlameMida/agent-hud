"""The 24-unit glyphs used by the icon set, the layout guide and the pipeline."""

from graphics import THEMES, Sheet, at, disk, keycap, line, mark, rect, render, shape

MODULES = (
    "status",
    "model",
    "context",
    "project",
    "git",
    "duration",
    "cost",
    "quota",
    "cache",
    "tokens",
    "speed",
    "tools",
    "agents",
    "tasks",
    "mcp",
    "environment",
    "session",
    "memory",
)


def icon(name, x, y, size, t):
    violet, ink, orange, cut = t.purple, t.ink, t.orange, t.inverse
    if name == "status":
        s = line("M2 13H6.5L9.5 5L14.5 20L18 11H22", violet, 2.8) + disk(
            9.5, 5, 2.4, orange
        )
    elif name == "model":
        s = shape(
            "M10.1 1.9Q12 .9 13.9 1.9L20 5.2Q22 6.2 22 8.4V15.6Q22 17.8 20 18.8L13.9 22.1Q12 23.1 10.1 22.1L4 18.8Q2 17.8 2 15.6V8.4Q2 6.2 4 5.2Z",
            violet,
        )
        s += line("M3.9 7.3L12 11.7L20.1 7.3M12 11.7V21", cut, 1.7)
    elif name == "context":
        s = rect(1.2, 2.6, 21.6, 18.8, violet, 4.6)
        for j, h in enumerate([5, 11, 8]):
            s += rect(5 + j * 5.4, 17.5 - h, 3.2, h, cut, 1.6)
    elif name == "project":
        s = shape(
            "M1 7Q1 3 4.7 3H9L12 6H19Q23 6 23 10V17Q23 21 19 21H5Q1 21 1 17Z", violet
        )
        s += line("M3.6 10H20.4", cut, 1.65) + rect(14.1, 14, 5, 3, cut, 1.4)
    elif name == "git":
        s = line("M6 7V17M6 17C6 11 18 14 18 7", ink, 2.5)
        for a, b, c in [(6, 5, ink), (6, 19, ink), (18, 5, orange)]:
            s += disk(a, b, 4.1, c) + disk(a, b, 1.75, cut)
    elif name == "duration":
        s = (
            disk(12, 13.5, 9.5, ink)
            + rect(8, 0.75, 8, 2.5, ink, 1.25)
            + line("M12 8V13.5L16 16", cut, 2.2)
        )
    elif name == "cost":
        s = shape(
            "M2 8V6Q2 4.7 4 4L16 1Q18 1 18 3V6H19Q22 6 22 9V18Q22 21 19 21H5Q2 21 2 18Z",
            violet,
        )
        s += (
            line("M5 7H15", cut, 1.65)
            + rect(13.1, 10.5, 9.9, 6, cut, 2.7)
            + disk(16.4, 13.5, 1.45, orange)
        )
    elif name == "quota":
        s = line("M3.7 18.3A9.5 9.5 0 1 1 20.3 18.3", ink, 3.4)
        s += line("M12 15L16 10", orange, 2.6) + disk(12, 15, 2.55, orange)
    elif name == "cache":
        s = shape("M1 7L12 1L23 7L12 13Z", violet)
        s += line("M3 12L12 17L21 12M3 17L12 22L21 17", ink, 2.4)
    elif name == "tokens":
        s = line("M2 7V18Q2 22 6 22H15", ink, 2.1)
        s += shape("M5 5Q5 1 9 1H15L22 8V15Q22 19 18 19H9Q5 19 5 15Z", violet)
        s += line("M15 3.8V8H19M9 10H12M9 14H17", cut, 1.65)
    elif name == "speed":
        s = line("M2 18L9 11L13 15L22 5M15 5H22V12", violet, 2.8) + disk(
            3, 6, 2.15, orange
        )
    elif name == "tools":
        s = shape(
            "M15.7 1.9A6.5 6.5 0 0 0 8.9 10.6L2.4 17.1A3.2 3.2 0 0 0 6.9 21.6L13.4 15.1A6.5 6.5 0 0 0 22.1 8.3L17.8 12.1L13.6 10.4L11.9 6.2Z",
            ink,
        ) + disk(5.3, 18.7, 1.3, cut)
    elif name == "agents":
        s = line("M12 8V12M5 16V12H19V16", ink, 2.4) + rect(
            7.8, 1, 8.4, 8.4, violet, 2.6
        )
        s += rect(1, 14.7, 8, 8, violet, 2.5) + rect(15, 14.7, 8, 8, orange, 2.5)
    elif name == "tasks":
        s = line("M2 5L4.3 7.4L8 3.4M2 12L4.3 14.4L8 10.4", violet, 2.3)
        s += line("M12.5 5H21M12.5 12H21M12.5 19H18", ink, 2.3) + disk(
            4.5, 19.4, 1.75, orange
        )
    elif name == "mcp":
        s = line(
            "M3.4 3V6M9.6 3V6M6.5 12V15.5C6.5 23.5 17.5 23.5 17.5 15.5V12", ink, 2.45
        )
        s += (
            rect(1, 5.7, 11, 7.8, violet, 3.2)
            + disk(17.5, 8.45, 4.45, orange)
            + disk(17.5, 8.45, 1.8, cut)
        )
    elif name == "environment":
        s = rect(1, 2, 22, 17, ink, 4) + rect(7.5, 20, 9, 2.5, ink, 1.25)
        s += line("M6 7L9.5 10.5L6 14M12 14H17.5", cut, 2.05)
    elif name == "session":
        s = shape(
            "M1 7Q1 2 6 2H18Q23 2 23 7V13Q23 18 18 18H11L5 22.5V18Q1 17 1 13Z", violet
        )
        s += line("M6 8H18M6 12H13", cut, 2)
    elif name == "memory":
        s = rect(4.05, 4.05, 15.9, 15.9, ink, 3.6)
        for j in (7, 12, 17):
            s += line(f"M{j} 2V5M{j} 19V22M2 {j}H5M19 {j}H22", ink, 2.25)
        s += rect(8, 8, 8, 8, cut, 2.3) + rect(10.5, 10.5, 3, 3, ink, 1)
    else:
        raise ValueError(name)
    return at(x, y, size / 24, s)


def export_modules(folder):
    folder.mkdir(parents=True, exist_ok=True)
    for name in MODULES:
        sheet = Sheet(24, 24, name, f"agent-hud · {name} module")
        (folder / f"{name}.svg").write_text(
            sheet.adaptive(lambda t, name=name: icon(name, 0, 0, 24, t))
        )
    for t in THEMES:
        sheet = Sheet(1200, 512, "Module icons", ", ".join(MODULES))
        art = rect(0, 0, 1200, 512, t.paper) + mark(35, 24, 39, t)
        art += sheet.text(91, 55, "Module icons", 30, t.ink, "word", -0.9)
        art += sheet.text(
            1165, 51, "18 modules   /   24 × 24", 17, t.muted, "code", anchor="end"
        )
        for i, name in enumerate(MODULES):
            x = 32 + (i % 6) * 191
            y = 87 + (i // 6) * 138
            art += keycap(x, y, 181, 125, t.panel, t.line, 20)
            art += icon(name, x + 70.5, y + 21, 40, t)
            art += sheet.text(
                x + 90.5, y + 94, name, 17.8, t.ink, "code", -0.2, "center"
            )
        (folder / f"contact-sheet-{t.name}.png").write_bytes(
            render(sheet.svg(art), 1.5)
        )
