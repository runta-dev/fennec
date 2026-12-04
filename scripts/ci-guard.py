#!/usr/bin/env python3
import argparse
import os
import signal
import subprocess
import tempfile
import time


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--label", default="ci")
    parser.add_argument("--timeout", type=float, default=150 * 60)
    parser.add_argument("command", nargs=argparse.REMAINDER)
    args = parser.parse_args()
    command = args.command[1:] if args.command[:1] == ["--"] else args.command
    if not command or args.timeout <= 0:
        parser.error("a command and a positive timeout are required")
    interrupted = 0

    def cancel(signum, frame):
        nonlocal interrupted
        interrupted = signum

    for signum in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        signal.signal(signum, cancel)
    parent = os.getppid()
    with tempfile.TemporaryDirectory(prefix="fennec-ci-") as directory:
        simulators = os.path.join(directory, "simulators")
        environment = dict(os.environ, FENNEC_CI_GUARD_SIMULATORS=simulators,
                           FENNEC_CI_GUARD_ACTIVE="1")
        child = subprocess.Popen(command, start_new_session=True, env=environment)
        deadline = time.monotonic() + args.timeout
        result = 125
        try:
            while True:
                if interrupted:
                    result = 128 + interrupted
                    break
                if os.getppid() != parent:
                    result = 125
                    break
                if time.monotonic() >= deadline:
                    print(f"{args.label}: outer timeout expired", flush=True)
                    result = 124
                    break
                status = child.poll()
                if status is not None:
                    result = status if status >= 0 else 128 - status
                    break
                time.sleep(0.05)
        finally:
            for signum in (signal.SIGINT, signal.SIGTERM, signal.SIGKILL):
                try:
                    os.killpg(child.pid, signum)
                except (ProcessLookupError, PermissionError):
                    break
                if signum != signal.SIGKILL:
                    time.sleep(1)
            child.wait()
            if os.path.exists(simulators):
                with open(simulators) as stream:
                    devices = set(stream.read().splitlines())
                for device in devices:
                    try:
                        subprocess.run(["xcrun", "simctl", "shutdown", device],
                                       timeout=2, stdout=subprocess.DEVNULL,
                                       stderr=subprocess.DEVNULL, check=False)
                    except (OSError, subprocess.TimeoutExpired):
                        pass
        return result


if __name__ == "__main__":
    raise SystemExit(main())
