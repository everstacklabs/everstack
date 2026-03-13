#!/bin/sh
# Browser sidecar entrypoint.
# Launches Chromium with CDP and optionally Xvfb + noVNC for headed mode.
# Never exits — restarts Chromium on crash so the pod stays Running.
#
# Environment variables:
#   BROWSER_HEADLESS  - "true" (default) or "false"
#   BROWSER_CDP_PORT  - CDP debugging port (default: 9222)
#   BROWSER_VNC_PORT  - noVNC websocket port (default: 6080)

CDP_PORT="${BROWSER_CDP_PORT:-9222}"
VNC_PORT="${BROWSER_VNC_PORT:-6080}"
HEADLESS="${BROWSER_HEADLESS:-true}"

# Ensure writable dirs exist (tmpfs mounts may be empty)
mkdir -p /tmp/browser-home /tmp/chromium-data /tmp/.X11-unix 2>/dev/null || true

CHROMIUM_FLAGS="--no-first-run --disable-gpu --disable-dev-shm-usage --no-sandbox \
  --disable-background-networking --disable-sync \
  --user-data-dir=/tmp/chromium-data \
  --remote-debugging-port=${CDP_PORT} --remote-debugging-address=0.0.0.0"

if [ "$HEADLESS" = "false" ]; then
    # Headed mode: start virtual display + VNC
    Xvfb :99 -screen 0 1280x720x24 &
    sleep 1
    x11vnc -display :99 -nopw -listen 0.0.0.0 -forever -bg >/dev/null 2>&1
    websockify --web /usr/share/novnc "${VNC_PORT}" localhost:5900 &
    export DISPLAY=:99
    CHROMIUM_FLAGS="${CHROMIUM_FLAGS} --display=:99"
else
    CHROMIUM_FLAGS="${CHROMIUM_FLAGS} --headless=new"
fi

echo "Browser sidecar starting (headless=${HEADLESS}, cdp_port=${CDP_PORT})"

# Retry loop — if Chromium crashes, restart it. Never exit so the pod
# stays in Running phase and the main sandbox container keeps working.
while true; do
    echo "Launching Chromium..."
    chromium ${CHROMIUM_FLAGS} about:blank 2>&1 || true
    echo "Chromium exited, restarting in 2s..."
    sleep 2
done
