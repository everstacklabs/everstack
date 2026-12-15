"""Managed guest only. Output is limited to connection state, IPv4 and SSH readiness."""
import fcntl
import hashlib
import ipaddress
import json
import os
import platform
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.request
from pathlib import Path

key = os.environ.pop("SANDBOX_TAILSCALE_AUTH_KEY", "")
os.environ.clear()
os.environ.update(PATH="/usr/bin:/bin", HOME="/root", LANG="C.UTF-8")
os.umask(0o077)
op, hostname = sys.argv[1:]
directory = Path("/var/lib/everstack-tailnet")
if not directory.exists() and op in ("tailscale/status", "tailscale/leave"):
    print("disconnected")
    sys.exit(0)
directory.mkdir(mode=0o700, exist_ok=True)
lock = (directory / "lock").open("a")
fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
sock = directory / "tailscaled.sock"
client = directory / "tailscale"
daemon = directory / "tailscaled"


def install():
    # Older managed images lack both binaries. Check the pinned archive
    # before extracting only the two expected regular files.
    arch, digest = {
        "x86_64": ("amd64", "c5913f5e0ffe507759df6bdc318c6668b808dd798dd48ccdb085403c3b702eb7"),
        "aarch64": ("arm64", "76acc25127c51ea02241030e996e986144d8b9e1097140bba84bd37853ed0c28"),
    }[platform.machine()]
    name = "tailscale_1.106.6_" + arch
    with tempfile.TemporaryDirectory(dir=directory) as tmp:
        archive = Path(tmp) / "release.tgz"
        with urllib.request.urlopen("https://pkgs.tailscale.com/stable/" + name + ".tgz", timeout=15) as src, archive.open("wb") as dst:
            h = hashlib.sha256()
            while chunk := src.read(262144):
                if dst.tell() + len(chunk) > 64 << 20:
                    raise ValueError()
                h.update(chunk)
                dst.write(chunk)
        if h.hexdigest() != digest:
            raise ValueError()
        with tarfile.open(archive) as tar:
            for binary in (client, daemon):
                member = tar.getmember(name + "/" + binary.name)
                if not member.isfile():
                    raise ValueError()
                path = Path(tmp) / binary.name
                with tar.extractfile(member) as src, path.open("wb") as dst:
                    shutil.copyfileobj(src, dst)
                path.chmod(0o700)
                path.replace(binary)


def cli(*args, data=b"", timeout=4):
    return subprocess.run([client, "--socket=" + str(sock), *args], input=data,
                          capture_output=True, check=True, timeout=timeout).stdout


def status():
    state = json.loads(cli("status", "--json", "--peers=false"))
    if state["BackendState"] != "Running":
        return "disconnected"
    ip = next(ipaddress.IPv4Address(x) for x in state["TailscaleIPs"] if ":" not in x)
    prefs = json.loads(cli("debug", "prefs"))
    ssh = prefs.get("RunSSH") and not prefs.get("ShieldsUp")
    return f"connected {ip} {'ssh' if ssh else 'private'}"


def main():
    if op == "tailscale/join":
        if not key:
            raise ValueError()
        if not (client.exists() and daemon.exists()):
            install()
        if not sock.is_socket():
            proc = subprocess.Popen([daemon, "--tun=userspace-networking", "--state=mem:", "--statedir=/run/everstack-ssh",
                                     "--socket=" + str(sock), "--socks5-server=127.0.0.1:1055",
                                     "--outbound-http-proxy-listen=127.0.0.1:1055"],
                                    stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                                    stderr=subprocess.DEVNULL, start_new_session=True)
            for _ in range(50):
                if proc.poll() is not None:
                    raise RuntimeError()
                if sock.is_socket():
                    break
                time.sleep(0.1)
        if status() != "disconnected":
            raise RuntimeError()
        cli("up", "--auth-key=file:/dev/stdin", "--hostname=" + hostname,
            "--accept-dns=false", "--accept-routes=false", "--shields-up", "--reset",
            "--timeout=20s", data=key.encode(), timeout=23)
    elif not sock.is_socket():
        return "disconnected"
    elif op == "tailscale/leave":
        if json.loads(cli("status", "--json", "--peers=false"))["BackendState"] != "NeedsLogin":
            cli("logout")
        return "disconnected"
    elif op == "tailscale/ssh/enable":
        cli("set", "--shields-up=false", "--ssh")
    elif op == "tailscale/ssh/disable":
        cli("set", "--ssh=false", "--shields-up")
    elif op != "tailscale/status":
        raise ValueError()
    return status()


try:
    print(main())
except Exception:
    # Never relay auth errors, private peer information or daemon logs.
    sys.exit(1)
