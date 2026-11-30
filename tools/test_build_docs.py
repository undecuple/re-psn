"""Check the documentation build entry point without running Doxygen."""

import os
from pathlib import Path
import subprocess
import unittest


ROOT = Path(__file__).resolve().parents[1]


class BuildDocsTest(unittest.TestCase):
    def test_script_and_config(self):
        script = ROOT / "scripts" / "build-docs.sh"
        self.assertTrue(script.is_file())
        self.assertTrue(os.access(script, os.X_OK))
        subprocess.run(["sh", "-n", str(script)], check=True)

        config = (ROOT / "docs" / "Doxyfile").read_text(encoding="utf-8")
        settings = {}
        for line in config.splitlines():
            if line.strip() and not line.lstrip().startswith("#"):
                key, value = line.split("=", 1)
                settings[key.strip()] = value.strip()

        expected = {
            "INPUT": "client/psnr.h client/psnr_app.h client/examples",
            "RECURSIVE": "NO",
            "EXTRACT_ALL": "NO",
            "WARN_IF_UNDOCUMENTED": "YES",
            "WARN_AS_ERROR": "FAIL_ON_WARNINGS",
            "GENERATE_LATEX": "NO",
            "HAVE_DOT": "NO",
            "SEARCHENGINE": "YES",
            "PROJECT_NUMBER": '"$(RE_PSN_DOCS_VERSION)"',
            "OUTPUT_DIRECTORY": '"$(RE_PSN_DOCS_OUTPUT)"',
        }
        for key, value in expected.items():
            with self.subTest(key=key):
                self.assertEqual(settings.get(key), value)

    def run_script(self, output):
        """Run the script with a stand-in doxygen that records being called and does nothing else."""
        import tempfile
        with tempfile.TemporaryDirectory() as tmp:
            fake = Path(tmp) / "bin"
            fake.mkdir()
            marker = Path(tmp) / "called"
            stub = fake / "doxygen"
            stub.write_text('#!/bin/sh\n[ "$1" = "--version" ] && echo 0.0 && exit 0\n: > "%s"\n' % marker)
            stub.chmod(0o755)
            env = dict(os.environ, PATH="%s:%s" % (fake, os.environ.get("PATH", "")))
            result = subprocess.run(
                ["sh", str(ROOT / "scripts" / "build-docs.sh"), output(tmp)],
                env=env, capture_output=True, text=True, cwd=tmp)
            return result, marker.exists()

    def test_refuses_an_output_directory_inside_the_repository(self):
        result, called = self.run_script(lambda tmp: str(ROOT / "docs-build-test-output"))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("outside the repository", result.stderr)
        self.assertFalse(called)
        self.assertFalse((ROOT / "docs-build-test-output").exists())

    def test_refuses_a_dollar_sign_in_the_output_path(self):
        result, called = self.run_script(lambda tmp: str(Path(tmp) / "$(HOME)"))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("dollar sign", result.stderr)
        self.assertFalse(called)

    def test_runs_doxygen_for_an_output_directory_outside_the_repository(self):
        result, called = self.run_script(lambda tmp: str(Path(tmp) / "out dir"))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(called)
