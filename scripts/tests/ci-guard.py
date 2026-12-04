import fcntl
import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time
import unittest


ROOT = Path(__file__).resolve().parents[2]
GUARD = ROOT / "scripts/ci-guard.py"


class GuardTests(unittest.TestCase):
    def start(self, command, timeout=10):
        process = subprocess.Popen([sys.executable, str(GUARD), "--timeout",
                                    str(timeout), "--", *command])
        self.addCleanup(self.stop, process)
        return process

    def stop(self, process):
        if process.poll() is None:
            process.terminate()
            process.wait(timeout=6)

    def await_file(self, path):
        deadline = time.monotonic() + 10
        while not path.exists() or not path.read_text().strip():
            self.assertLess(time.monotonic(), deadline, str(path))
            time.sleep(0.05)
        return int(path.read_text().strip())

    def assert_stopped(self, pid):
        status = subprocess.run(["ps", "-p", str(pid), "-o", "stat="],
                                capture_output=True, text=True).stdout.strip()
        self.assertTrue(not status or status.startswith("Z"), (pid, status))

    def test_exit_status(self):
        for expected in (0, 7):
            with self.subTest(expected=expected):
                process = self.start(["sh", "-c", f"exit {expected}"])
                self.assertEqual(process.wait(timeout=6), expected)

    def test_timeout_kills_term_ignoring_descendant(self):
        with tempfile.TemporaryDirectory() as directory:
            child_file = Path(directory) / "child"
            command = ["sh", "-c",
                       """sh -c 'trap "" TERM; echo $$ > "$1"; while :; do sleep 1; done' sh "$1" & wait""",
                       "sh", str(child_file)]
            process = self.start(command, timeout=1)
            child = self.await_file(child_file)
            self.assertEqual(process.wait(timeout=6), 124)
            self.assert_stopped(child)

    def test_cancel_releases_lock_and_preserves_unrelated_process(self):
        unrelated = subprocess.Popen(["sleep", "30"])
        self.addCleanup(self.stop, unrelated)
        for signum in (signal.SIGINT, signal.SIGTERM):
            with self.subTest(signum=signum), tempfile.TemporaryDirectory() as directory:
                child_file = Path(directory) / "child"
                lock_file = Path(directory) / "lock"
                command = ["sh", "-c",
                           """exec 9>"$1"; perl -MFcntl=:flock -e 'open(my $handle, ">&=", 9) or die; flock($handle, LOCK_EX) or die'; """
                           """sh -c 'trap "" TERM; echo $$ > "$1"; while :; do sleep 1; done' sh "$2" 9>&- & wait""",
                           "sh", str(lock_file), str(child_file)]
                process = self.start(command)
                child = self.await_file(child_file)
                with lock_file.open("w") as lock:
                    with self.assertRaises(BlockingIOError):
                        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    process.send_signal(signum)
                    self.assertEqual(process.wait(timeout=6), 128 + signum)
                    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                self.assert_stopped(child)
                self.assertIsNone(unrelated.poll())

    @unittest.skipUnless(sys.platform == "darwin" and
                         os.environ.get("FENNEC_CI_GUARD_XCODE_TEST") == "1",
                         "explicit native cancellation diagnostic")
    def test_xcodebuild_cancellation(self):
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory)
            project = work / "Guard.xcodeproj"
            project.mkdir()
            (project / "project.pbxproj").write_text("""{
archiveVersion = 1; classes = {}; objectVersion = 56;
objects = {
111111111111111111111111 = { isa = PBXProject; buildConfigurationList = 555555555555555555555555; compatibilityVersion = "Xcode 14.0"; mainGroup = 222222222222222222222222; targets = (333333333333333333333333); };
222222222222222222222222 = { isa = PBXGroup; children = (); sourceTree = "<group>"; };
333333333333333333333333 = { isa = PBXAggregateTarget; buildConfigurationList = 555555555555555555555555; buildPhases = (444444444444444444444444); dependencies = (); name = Guard; productName = Guard; };
444444444444444444444444 = { isa = PBXShellScriptBuildPhase; buildActionMask = 2147483647; files = (); inputPaths = (); outputPaths = (); runOnlyForDeploymentPostprocessing = 0; shellPath = /bin/sh; shellScript = "echo $$ > $SRCROOT/phase; while :; do sleep 1; done"; };
555555555555555555555555 = { isa = XCConfigurationList; buildConfigurations = (666666666666666666666666); defaultConfigurationIsVisible = 0; defaultConfigurationName = Debug; };
666666666666666666666666 = { isa = XCBuildConfiguration; buildSettings = {}; name = Debug; };
}; rootObject = 111111111111111111111111;
}
""")
            process = self.start(["sh", "-c",
                                  """exec 9>"$1/lock"; perl -MFcntl=:flock -e 'open(my $handle, ">&=", 9) or die; flock($handle, LOCK_EX) or die'; """
                                  'xcodebuild -quiet -project "$1/Guard.xcodeproj" -target Guard build 9>&- & echo $! > "$1/xcode"; wait',
                                  "sh", directory], timeout=60)
            xcode = self.await_file(work / "xcode")
            phase = self.await_file(work / "phase")
            process.send_signal(signal.SIGINT)
            self.assertEqual(process.wait(timeout=6), 130)
            self.assert_stopped(xcode)
            self.assert_stopped(phase)
            with (work / "lock").open("w") as lock:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)


if __name__ == "__main__":
    unittest.main()
