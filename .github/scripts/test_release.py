from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import release


class ReleaseTests(unittest.TestCase):
    def test_only_requested_notes(self):
        log = "## Unreleased\nPending\n## v2.1.0-rc.1 - 2026-12-20\n### Files\nNew\n## v2.0.0 - 2026-12-19\nOld"
        notes = release.release_notes(log, "2.1.0-rc.1", "v2.1.0-rc.1")
        self.assertIn("### Files\nNew", notes)
        self.assertNotIn("Pending", notes)
        self.assertNotIn("Old", notes)

    def test_invalid_tag_or_notes_block_release(self):
        entry = "## v2.0.0 - 2026-12-20\nUpdated\n"
        for log, tag in [(entry, "v2.0.1"), ("", "v2.0.0"), (entry * 2, "v2.0.0"),
                         (entry.splitlines()[0] + "\n\n## Older\nOther", "v2.0.0")]:
            with self.subTest(tag=tag, log=log), self.assertRaises(ValueError):
                release.release_notes(log, "2.0.0", tag)

    def test_unique_matrix_and_architecture(self):
        matrix = list(release.targets())
        for key in ("target", "binary"):
            self.assertEqual(len(matrix), len({row[key] for row in matrix}))
        arm = next(row for row in matrix if row["target"] == "linux-armv7")
        info = "build GOOS=linux\nbuild GOARCH=arm\nbuild -tags=embedweb\nbuild GOARM=7"
        with patch("subprocess.check_output", return_value=info):
            release.check_binary("meowpan", arm)
            with self.assertRaisesRegex(ValueError, "GOARCH"):
                release.check_binary("meowpan", dict(arm, arch="386"))

    def test_archives_only_include_selected_files(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            (root / ".env").write_text("local")
            source = root / "download"
            source.write_bytes(b"program")
            release.archive(root / "server.tar.gz", {"meowpan": source})
            with tarfile.open(root / "server.tar.gz") as bundle:
                self.assertEqual(bundle.getnames(), ["meowpan"])
                self.assertEqual(bundle.getmember("meowpan").mode, 0o755)
            release.archive(root / "server.zip", {"meowpan.exe": source})
            with zipfile.ZipFile(root / "server.zip") as bundle:
                self.assertEqual(bundle.namelist(), ["meowpan.exe"])
                self.assertEqual(bundle.read("meowpan.exe"), b"program")
