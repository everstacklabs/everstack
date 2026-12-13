#!/usr/bin/python3 -I
"""Local X11 desktop for an opted-in sandbox. Never listens on a TCP port."""
import base64
import fcntl
import io
import os
import pwd
import secrets
import subprocess
import sys
import time

from PIL import ImageGrab

DISPLAY = ":99"
WIDTH, HEIGHT = 1440, 900


def desktop_user():
    user = pwd.getpwnam("sandbox")
    if os.getuid() == 0:
        os.setgroups([])
        os.setgid(user.pw_gid)
        os.setuid(user.pw_uid)
    if os.getuid() != user.pw_uid:
        raise RuntimeError("desktop requires the sandbox user")
    os.umask(0o077)
    os.environ.clear()
    os.environ.update(
        HOME=user.pw_dir, USER=user.pw_name, LOGNAME=user.pw_name,
        DISPLAY=DISPLAY, LANG="C.UTF-8", PATH="/usr/bin:/bin:/usr/local/bin",
        XAUTHORITY=user.pw_dir + "/.Xauthority",
    )
    os.chdir("/workspace")


def ready():
    result = subprocess.run(
        ["xdotool", "getdisplaygeometry"], capture_output=True, timeout=2, check=False,
    )
    return result.returncode == 0 and result.stdout.strip() == b"1440 900"


def spawn(*argv):
    return subprocess.Popen(
        argv, start_new_session=True, stdin=subprocess.DEVNULL,
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )


def start():
    # Concurrent viewers must share the same X server and cookie.
    with open(os.environ["HOME"] + "/.everstack-display.lock", "a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if ready():
            return
        cookie = secrets.token_hex(16)
        subprocess.run(
            ["xauth", "-q", "-"], input=f"add {DISPLAY} MIT-MAGIC-COOKIE-1 {cookie}\n",
            text=True, check=True, timeout=3, capture_output=True,
        )
        server = spawn(
            "Xvfb", DISPLAY, "-screen", "0", f"{WIDTH}x{HEIGHT}x24",
            "-nolisten", "tcp", "-auth", os.environ["XAUTHORITY"], "-noreset",
        )
        try:
            for _ in range(60):
                if server.poll() is not None:
                    raise RuntimeError("display exited")
                if ready():
                    break
                time.sleep(.05)
            else:
                raise RuntimeError("display timeout")
            wm = spawn("openbox", "--sm-disable")
            # Wait for the WM to claim the screen before mapping the first window.
            # Starting both at once can leave the terminal unmapped on slow boots.
            for _ in range(60):
                if wm.poll() is not None:
                    raise RuntimeError("window manager exited")
                if subprocess.run(["xdotool", "get_desktop"], capture_output=True,
                                  timeout=2, check=False).returncode == 0:
                    break
                time.sleep(.05)
            else:
                raise RuntimeError("window manager timeout")
            terminal = spawn(
                "xterm", "-title", "Everstack workspace", "-geometry", "102x30+72+56",
                "-fa", "DejaVu Sans Mono", "-fs", "14",
                "-bg", "#0e1116", "-fg", "#e6e8ed", "-cr", "#a49bff", "-e", "/bin/bash", "-l",
            )
            # Give callers a usable screen before reporting a successful start.
            for _ in range(100):
                if wm.poll() is not None or terminal.poll() is not None:
                    raise RuntimeError("window manager or terminal exited")
                if subprocess.run(["xdotool", "search", "--onlyvisible", "--class", "XTerm"],
                                  capture_output=True, timeout=2, check=False).returncode == 0:
                    return
                time.sleep(.05)
            raise RuntimeError("terminal timeout")
        except Exception:
            if server.poll() is None:
                server.terminate()
            raise


def capture(fmt, quality):
    if fmt not in ("jpeg", "png") or not 1 <= quality <= 100:
        raise ValueError("invalid capture format")
    with ImageGrab.grab(xdisplay=DISPLAY) as image:
        # Allow for base64 expansion under the 1 MiB toolbox output limit.
        for level in ([quality, 55, 35, 20] if fmt == "jpeg" else [quality]):
            buf = io.BytesIO()
            image.save(buf, format=fmt, quality=min(quality, level))
            if buf.tell() <= 750_000:
                sys.stdout.buffer.write(base64.b64encode(buf.getvalue()))
                return
    raise RuntimeError("frame too large")


def main():
    action = sys.argv[1]
    text = os.environ.pop("EVS_DESKTOP_INPUT", "")
    desktop_user()
    if action == "start":
        start()
        print("ready")
    elif action == "status":
        print("ready" if ready() else "stopped")
    elif action == "capture":
        capture(sys.argv[2], int(sys.argv[3]))
    elif action == "type":
        subprocess.run(
            ["xdotool", "type", "--clearmodifiers", "--delay", "1", "--file", "-"],
            input=text.encode("utf-8"), timeout=5, check=True, capture_output=True,
        )
    elif action == "input":
        # The gateway passes a validated argv of pointer or keyboard operations.
        os.execv("/usr/bin/xdotool", ["xdotool"] + sys.argv[2:])
    else:
        raise ValueError("unknown action")


if __name__ == "__main__":
    try:
        main()
    except Exception:
        sys.exit("Desktop operation unavailable")
