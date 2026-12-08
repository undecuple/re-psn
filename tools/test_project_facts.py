"""Tests for tools/project_facts.py: the committed label is current, deterministic, self-contained and fits its boxes.

    python3 -m unittest            # from the repository root
"""
import importlib.util
import json
import io
import contextlib
import pathlib
import re
import tempfile
import unittest
import xml.etree.ElementTree as ET

HERE = pathlib.Path(__file__).resolve().parent
ROOT = HERE.parent
_spec = importlib.util.spec_from_file_location("re_psn_project_facts", HERE / "project_facts.py")
pf = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(pf)


class ProjectFactsTest(unittest.TestCase):
    def test_committed_label_is_current(self):
        svg = pf.render(pf.read_version(ROOT))
        self.assertEqual((ROOT / pf.OUT).read_text(encoding="utf-8"), svg, "run python3 tools/project_facts.py")

    def test_output_is_deterministic_and_carries_the_version(self):
        a, b = pf.render("1.2.3"), pf.render("1.2.3")
        self.assertEqual(a, b)
        self.assertIn("version 1.2.3;", a)
        self.assertNotIn("{version}", a)

    def test_svg_is_self_contained(self):
        root = ET.fromstring(pf.render("1.2.3"))
        tags = {n.tag.split("}")[-1] for n in root.iter()}
        self.assertEqual(tags - {"svg", "rect", "line", "text", "tspan"}, set())
        for n in root.iter():
            for k, v in n.attrib.items():
                self.assertNotIn("http", v.replace("http://www.w3.org/2000/svg", ""), k)
                self.assertFalse(k.split("}")[-1].startswith("on") or k.split("}")[-1] == "href", k)
        used = set(re.findall(r'(?:fill|stroke)="(#[0-9a-f]+)"', pf.render("1.2.3")))
        self.assertEqual(used, {pf.BG, pf.BAR, pf.HEAD, pf.TEXT, pf.ACCENT, pf.RULE})
        # and every one of them is a dark token of the site palette
        dark = set(json.loads((ROOT / "docs/art/palette.json").read_text(encoding="utf-8"))["modes"]["dark"].values())
        self.assertLessEqual(used, dark)

    def test_every_line_fits_inside_its_box(self):
        for heading, items in pf.LABEL["boxes"]:
            for item in items:
                for text in item[1:]:
                    for line in pf.lines(text.format(version="10.20.30"), pf.WRAP):
                        self.assertLessEqual(len(line), pf.WRAP, line)

    def test_warning_labels_keep_the_space_after_them(self):
        # A renderer may drop a space that starts a text run, which showed as "Do not use:as a public service".
        root = ET.fromstring(pf.render("1.2.3"))
        labels = [i[1] for _, items in pf.LABEL["boxes"] for i in items if i[0] == "note"]
        found = 0
        for t in root.iter("{http://www.w3.org/2000/svg}text"):
            spans = list(t)
            if len(spans) == 2 and spans[0].text in labels:
                found += 1
                self.assertEqual(t.get("{http://www.w3.org/XML/1998/namespace}space"), "preserve")
                self.assertTrue(spans[1].text.startswith(" ") and not spans[1].text.startswith("  "), spans[1].text)
        self.assertEqual(found, len(labels))

    def test_wrap_fits_the_widest_monospace_font(self):
        # 0.61 of the text size is the widest character in the fonts of FONT; a full line and its indent stay inside.
        inner = (pf.X1 - pf.X0) - 2 * pf.PAD
        self.assertLessEqual(pf.WRAP * pf.SIZE * 0.61, inner)

    def test_shown_size_matches_the_drawing_and_the_readme(self):
        root = ET.fromstring(pf.render("1.2.3"))
        w, h = (float(x) for x in root.attrib["viewBox"].split()[2:])
        self.assertEqual((w, float(root.attrib["width"])), (pf.W, pf.W * pf.SCALE))
        self.assertEqual(int(root.attrib["height"]), round(h * pf.SCALE))
        readme = (ROOT / "README.md").read_text(encoding="utf-8")
        self.assertIn('src="docs/project-facts.svg"', readme)
        self.assertIn('width="%d"' % round(pf.W * pf.SCALE), readme[readme.index("docs/project-facts.svg"):][:200])

    def test_words_the_site_also_refuses(self):
        # the same words tools/site.py keeps out of generated files
        self.assertIsNone(re.search(r"\b(AI|LLM|Claude|Anthropic|OpenAI|GPT)\b", pf.render("1.2.3")))

    def test_check_flags_a_stale_or_missing_file(self):
        with tempfile.TemporaryDirectory() as d:
            root = pathlib.Path(d)
            (root / "VERSION").write_text("1.2.3\n")
            out, err = io.StringIO(), io.StringIO()
            with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
                self.assertEqual(pf.main(["--root", d, "--check"]), 1)      # missing
                self.assertEqual(pf.main(["--root", d]), 0)
                self.assertEqual(pf.main(["--root", d, "--check"]), 0)
                (root / "VERSION").write_text("1.2.4\n")
                self.assertEqual(pf.main(["--root", d, "--check"]), 1)      # the version moved
            self.assertIn("run python3 tools/project_facts.py", err.getvalue())


if __name__ == "__main__":
    unittest.main()
