#!/usr/bin/env python3
"""Build and install the tagged Carl release for this user, with backups."""

from datetime import datetime, timezone
from hashlib import sha256
from pathlib import Path
import os
import shutil
import signal
import subprocess
import tempfile
import time


REPO = Path(__file__).resolve().parents[2]
HOME = Path.home()
STATE = HOME / ".local/state/agent-bridge"
BIN = HOME / ".local/bin"
NAMES = ("carl", "agent-bridge")


def digest(path: Path) -> str:
    return sha256(path.read_bytes()).hexdigest()


def active_carl():
    """Capture one interactive Carl's launch details without reading its chat."""
    found = []
    for proc in Path("/proc").iterdir():
        if not proc.name.isdecimal():
            continue
        try:
            if proc.stat().st_uid != os.getuid() or (proc / "comm").read_text().strip() != "carl":
                continue
            if not os.readlink(proc / "fd/0").startswith("/dev/pts/"):
                continue
            argv = [os.fsdecode(v) for v in (proc / "cmdline").read_bytes().split(b"\0") if v]
            env = dict(os.fsdecode(v).split("=", 1) for v in (proc / "environ").read_bytes().split(b"\0") if b"=" in v)
            cwd = os.readlink(proc / "cwd")
        except (OSError, ValueError):
            continue
        if argv and env.get("DISPLAY"):
            found.append((int(proc.name), argv[1:], env, cwd))
    if len(found) > 1:
        raise RuntimeError("multiple interactive Carl processes found; refusing to pick one")
    return found[0] if found else None


def restart_carl(previous) -> None:
    if previous is None:
        print("No interactive Carl process to restart")
        return
    pid, args, env, cwd = previous
    os.kill(pid, signal.SIGTERM)
    for _ in range(50):
        try:
            os.kill(pid, 0)
        except ProcessLookupError:
            break
        time.sleep(0.1)
    else:
        raise RuntimeError(f"Carl PID {pid} did not exit; new session was not launched")
    launch = ["/usr/bin/xfce4-terminal", "--disable-server", "--window", "--title=Carl", "--working-directory=" + cwd, "-x", str(BIN / "carl"), *args]
    subprocess.Popen(launch, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True)
    for _ in range(100):
        time.sleep(0.1)
        current = active_carl()
        if current is not None and current[0] != pid:
            print(f"Restarted interactive Carl: {pid} -> {current[0]}")
            return
    raise RuntimeError("new Carl terminal launched, but no interactive process appeared")


def main() -> None:
    version = (REPO / "VERSION").read_text().strip()
    tag = subprocess.check_output(
        ["git", "-C", str(REPO), "describe", "--exact-match", "--tags", "HEAD"],
        text=True,
    ).strip()
    if tag != f"v{version}" or subprocess.check_output(
        ["git", "-C", str(REPO), "status", "--porcelain"], text=True
    ).strip():
        raise RuntimeError("install requires a clean checkout at its matching version tag")

    STATE.mkdir(mode=0o700, parents=True, exist_ok=True)
    BIN.mkdir(mode=0o755, parents=True, exist_ok=True)
    previous = active_carl()
    build = Path(tempfile.mkdtemp(prefix=f"carl-{tag}-build-", dir=STATE))
    backup = STATE / f"carl-{tag}-backup-{datetime.now(timezone.utc):%Y%m%dT%H%M%SZ}"
    try:
        for name in NAMES:
            subprocess.run([str(HOME / ".local/bin/go"), "build", "-o", str(build / name), "."], cwd=REPO, check=True)
        expected = {name: digest(build / name) for name in NAMES}
        changed = False
        for name in NAMES:
            target = BIN / name
            if target.is_symlink() or (target.exists() and not target.is_file()):
                raise RuntimeError(f"refusing non-regular target: {target}")
            if target.exists() and digest(target) == expected[name]:
                continue
            changed = True
            backup.mkdir(mode=0o700, exist_ok=True)
            if target.exists():
                shutil.copy2(target, backup / name)
            stage = BIN / f".{name}.{tag}.new"
            shutil.copy2(build / name, stage)
            os.chmod(stage, 0o755)
            os.replace(stage, target)
        for name in NAMES:
            target = BIN / name
            if digest(target) != expected[name] or target.stat().st_mode & 0o777 != 0o755:
                raise RuntimeError(f"installed binary verification failed: {target}")
            print(f"{target}: {expected[name]}")
        if backup.exists():
            print(f"backup: {backup}")
        if changed:
            restart_carl(previous)
        else:
            print("Build already installed; interactive Carl left running")
    finally:
        shutil.rmtree(build)


if __name__ == "__main__":
    main()
