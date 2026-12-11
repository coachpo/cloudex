from contextlib import redirect_stdout
import importlib.util
import io
import json
import os
from pathlib import Path
import subprocess
from tempfile import TemporaryDirectory
import unittest


spec = importlib.util.spec_from_file_location("workspace_control", Path(__file__).with_name("workspace-control.py"))
workspace_control = importlib.util.module_from_spec(spec)
spec.loader.exec_module(workspace_control)


def git(*args):
    subprocess.run(["git", "-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid",
                    "-c", "commit.gpgsign=false", *args], check=True, capture_output=True)


class GitSnapshotTest(unittest.TestCase):
    def test_snapshot_does_not_write_the_index(self):
        # Writing the index takes index.lock, which fails Git commands running in the Workspace.
        self.addCleanup(os.chdir, os.getcwd())
        os.chdir(self.enterContext(TemporaryDirectory()))
        tracked = Path("tracked.txt")
        tracked.write_text("unchanged\n")
        git("init", "-q")
        git("add", tracked.name)
        git("commit", "-q", "-m", "fixture")
        # The same content with a newer mtime: Git would refresh the index entry.
        tracked.write_text("unchanged\n")
        stat = tracked.stat()
        os.utime(tracked, ns=(stat.st_atime_ns, stat.st_mtime_ns + 2_000_000_000))
        index = Path(".git/index")
        before = index.read_bytes(), index.stat().st_mtime_ns

        output = io.StringIO()
        with redirect_stdout(output):
            workspace_control.git_snapshot()

        self.assertEqual((index.read_bytes(), index.stat().st_mtime_ns), before)
        self.assertFalse(Path(".git/index.lock").exists())
        snapshot = json.loads(output.getvalue())
        self.assertEqual((snapshot["status"], snapshot["patch"], snapshot["truncated"]), ("", "", False))


if __name__ == "__main__":
    unittest.main()
