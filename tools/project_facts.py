#!/usr/bin/env python3
"""Generates docs/project-facts.svg, the "Project Facts" label on the README: what re-psn does, its limits and how to use it,
set out like the label on a medicine box. It is drawn like the website's panels (a header bar, monospace text, green
section marks) in the dark colours of docs/art/palette.json, on its own background, so it reads the same on a light or a
dark page.

    python3 tools/project_facts.py            # write docs/project-facts.svg
    python3 tools/project_facts.py --check    # write nothing; exit 1 when the file is missing or differs

The wording is in LABEL below; the version comes from VERSION, so a version bump needs this run again (docs/releasing.md).
Lines are wrapped here rather than by the viewer, at a width that fits every monospace font in FONT, so the file is the same
bytes everywhere and needs no font file, script or outside address.
"""
import argparse
import pathlib
import sys
import textwrap
from xml.sax.saxutils import escape

ROOT = pathlib.Path(__file__).resolve().parents[1]
OUT = "docs/project-facts.svg"
W, X0 = 520, 11                 # drawing width and the panel's left edge; the right edge is W - 11
X1 = W - 11
SCALE = 1.2                      # the file is shown at W * SCALE pixels: the same drawing, 20 percent larger, still sharp (it is vector)
PAD = 12                         # text starts this far inside the panel
SIZE, LEAD = 10.5, 14.5          # body text size and line height
# Monospace, as on the website: every font in FONT draws a character at most 0.61 of the text size wide, so a line of WRAP
# characters always fits the 474 units inside the panel and wrapping does not depend on which font the viewer has.
WRAP = 72
KEY_W = 19                       # characters in the key column of the ingredient rows
# The dark tokens of docs/art/palette.json (tools/test_project_facts.py checks that every colour here is one of them):
# bg1 the panel, bg3 its header bar and border, fg1 headings and labels, fg0 body text, green the section marks and
# bullets, grey0 the dashed rules.
BG, BAR, HEAD, TEXT, ACCENT, RULE = "#161719", "#2b2733", "#e1ffe5", "#9f9e99", "#a7d8b0", "#554a62"
FONT = "ui-monospace, Cascadia Mono, Menlo, Consolas, DejaVu Sans Mono, Liberation Mono, monospace"

# Each box is (heading, items). An item is ("bullet", text), ("note", label, text) or ("plain", text).
LABEL = {
    "title": "Project Facts",
    "serving": "Serving size: one group of friends, up to a public server anyone can join",
    "ingredient": [("Active ingredient", "re-psn server"),
                   ("Purpose", "answers a recompiled PS3 game's matchmaking and leaderboard calls")],
    "boxes": [
        ("Uses", [
            ("bullet", "keeps rooms, invite codes and leaderboards, for a few friends or a public server"),
            ("bullet", "tells each player where the others are; game traffic goes between players"),
            ("bullet", "hole punching for players behind routers, with an optional relay for when it fails"),
            ("bullet", "an optional desktop app to find servers, see their rooms, host, check a connection and keep a profile"),
        ]),
        ("Warnings", [
            ("note", "Do not expect:", "accounts. The server has no account of its own, so names are not protected; play on servers you trust."),
            ("note", "Not for:", "games you do not own. No game files, keys or firmware are included or needed."),
            ("note", "When using this product:", "other players in a room see your IP address. The status page lists every online ID, so keep it on your own machine (the default) or behind a token; the relay uses the host's bandwidth."),
            ("note", "Ask a maintainer or open an issue if:", "players cannot reach each other (a router that picks a new port for every destination cannot be punched) or anything looks wrong. Some features are unverified."),
        ]),
        ("Directions", [
            ("bullet", "get a release and check it with sha256sum -c SHA256SUMS"),
            ("bullet", "host: run ./re-psn (or the container); it listens on port 36100"),
            ("bullet", "players: point the game's client at host:36100, or add the server in the app"),
            ("bullet", "on different networks, forward the port, use a VPN or use a public server"),
        ]),
        ("Other information", [
            ("bullet", "version {version}; Linux amd64 and arm64, Windows amd64"),
            ("bullet", "licence MIT; unofficial, not affiliated with Sony"),
            ("bullet", "the Windows build is cross-built and has not been run by us; CI runs the server's tests on Windows"),
        ]),
        ("Inactive ingredients", [
            ("plain", "Go standard library, a C client (client/psnr.c), Docker or Podman (optional), a Tauri window (optional)"),
        ]),
        ("Questions or comments?", [
            ("plain", "github.com/undecuple/re-psn"),
        ]),
    ],
}


def text(x, y, s, size=SIZE, bold=False, fill=TEXT, anchor="start"):
    return (f'<text x="{x:g}" y="{y:g}" font-size="{size:g}" font-weight="{700 if bold else 400}" text-anchor="{anchor}" fill="{fill}">'
            f'{escape(s)}</text>')


def lines(s, width=WRAP):
    return textwrap.wrap(s, width=width, break_long_words=False, break_on_hyphens=False)


def dashed(y):
    return f'<line x1="{X0 + 1}" y1="{y:g}" x2="{X1 - 1}" y2="{y:g}" stroke="{RULE}" stroke-width="1" stroke-dasharray="3 3"/>'


def render(version):
    o, x = [], X0 + PAD
    o.append(f'<rect width="{W}" height="@H@" fill="{BG}"/>')
    # header bar, as on the website's panels: "> Project Facts" and the version
    o.append(f'<rect x="{X0}" y="{X0}" width="{X1 - X0}" height="34" fill="{BAR}"/>')
    o.append(text(x, X0 + 23, "> " + LABEL["title"], 15, True, HEAD))
    o.append(text(X1 - PAD, X0 + 23, "v" + version, SIZE, False, ACCENT, "end"))
    y = X0 + 34 + 20
    o.append(text(x, y, LABEL["serving"], SIZE, True, HEAD))
    y += 6
    for key, value in LABEL["ingredient"]:
        for i, ln in enumerate(lines(value, WRAP - KEY_W)):
            y += LEAD
            if i == 0:
                o.append(text(x, y, key, SIZE, True, HEAD))
            o.append(text(x + KEY_W * SIZE * 0.61, y, ln))
    y += 12
    for heading, items in LABEL["boxes"]:
        o.append(dashed(y))
        y += 20
        o.append(text(x, y, "> " + heading, 12, True, ACCENT))
        y += 2
        for item in items:
            kind = item[0]
            if kind == "note":
                y += 4
                body = lines(item[1] + " " + item[2])
                for i, ln in enumerate(body):
                    y += LEAD
                    if i == 0:
                        rest = ln[len(item[1]):].lstrip(" ")
                        # xml:space="preserve" keeps the space after the label: without it some renderers drop the space that starts a run
                        o.append(f'<text x="{x}" y="{y:g}" font-size="{SIZE:g}" fill="{TEXT}" xml:space="preserve"><tspan font-weight="700" fill="{HEAD}">{escape(item[1])}</tspan>'
                                 f'<tspan font-weight="400"> {escape(rest)}</tspan></text>')
                    else:
                        o.append(text(x, y, ln))
            elif kind == "bullet":
                for i, ln in enumerate(lines(item[1].format(version=version), WRAP - 2)):
                    y += LEAD
                    if i == 0:
                        o.append(f'<rect x="{x}" y="{y - 7:g}" width="4" height="4" fill="{ACCENT}"/>')
                    o.append(text(x + 2 * SIZE * 0.61, y, ln))
            else:
                for ln in lines(item[1]):
                    y += LEAD
                    o.append(text(x, y, ln))
        y += 14
    h = int(y + X0 - 4)
    o.append(f'<rect x="{X0 + 0.5}" y="{X0 + 0.5}" width="{X1 - X0 - 1}" height="{h - 2 * X0 - 1}" fill="none" stroke="{BAR}" stroke-width="1"/>')
    svg = (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {h}" width="{W * SCALE:g}" height="{round(h * SCALE)}" role="img" '
           f'aria-label="Project Facts: a label in the style of a drug facts panel, listing what re-psn does, its limits and how to use it" '
           f'font-family="{FONT}" text-rendering="geometricPrecision">' + "".join(o).replace("@H@", str(h)) + "</svg>\n")
    return svg


def read_version(root):
    return (root / "VERSION").read_text(encoding="utf-8").strip()


def main(argv=None):
    ap = argparse.ArgumentParser(description="Generate docs/project-facts.svg, or check it.")
    ap.add_argument("--check", action="store_true", help="write nothing; exit 1 if the file is missing or stale")
    ap.add_argument("--root", default=str(ROOT), help="repository root")
    a = ap.parse_args(argv)
    root = pathlib.Path(a.root)
    svg = render(read_version(root))
    path = root / OUT
    if a.check:
        if not path.exists() or path.read_bytes() != svg.encode("utf-8"):
            print(f"project-facts: {OUT} is missing or is not what this script generates (run python3 tools/project_facts.py)", file=sys.stderr)
            return 1
        print("project-facts: OK")
        return 0
    path.parent.mkdir(parents=True, exist_ok=True)
    with open(path, "w", encoding="utf-8", newline="\n") as f:
        f.write(svg)
    print(f"project-facts: wrote {OUT}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
