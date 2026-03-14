#!/bin/sh
# Browser sidecar entrypoint.
# Launches Chromium with CDP and the browser-streamer for live streaming.
# In headed mode, also starts Xvfb for Chromium to render into.
# Never exits — restarts Chromium on crash so the pod stays Running.
#
# Environment variables:
#   BROWSER_HEADLESS    - "true" (default) or "false"
#   BROWSER_CDP_PORT    - CDP debugging port (default: 9222)
#   BROWSER_STREAM_PORT - WebSocket streamer port (default: 6080)

CDP_PORT="${BROWSER_CDP_PORT:-9222}"
STREAM_PORT="${BROWSER_STREAM_PORT:-6080}"
HEADLESS="${BROWSER_HEADLESS:-true}"

# Ensure writable dirs exist (tmpfs mounts may be empty)
mkdir -p /tmp/browser-home /tmp/chromium-data /tmp/.X11-unix 2>/dev/null || true

CHROMIUM_FLAGS="--no-first-run --disable-gpu --disable-dev-shm-usage --no-sandbox \
  --disable-background-networking --disable-sync \
  --user-data-dir=/tmp/chromium-data \
  --remote-debugging-port=${CDP_PORT} --remote-debugging-address=0.0.0.0"

if [ "$HEADLESS" = "false" ]; then
    # Headed mode: start virtual display for Chromium to render into
    Xvfb :99 -screen 0 1280x720x24 &
    sleep 1
    export DISPLAY=:99
    CHROMIUM_FLAGS="${CHROMIUM_FLAGS} --display=:99"
else
    CHROMIUM_FLAGS="${CHROMIUM_FLAGS} --headless=new"
fi

echo "Browser sidecar starting (headless=${HEADLESS}, cdp_port=${CDP_PORT}, stream_port=${STREAM_PORT})"

# Start the browser-streamer in the background — it captures CDP screencast
# frames and serves them over WebSocket for the frontend viewer.
STREAMER_PORT="${STREAM_PORT}" \
STREAMER_CDP_URL="http://127.0.0.1:${CDP_PORT}" \
browser-streamer &
STREAMER_PID=$!

# Retry loop — if Chromium crashes, restart it. Never exit so the pod
# stays in Running phase and the main sandbox container keeps working.
while true; do
    echo "Launching Chromium..."
    chromium ${CHROMIUM_FLAGS} about:blank 2>&1 || true
    echo "Chromium exited, restarting in 2s..."
    sleep 2
done
