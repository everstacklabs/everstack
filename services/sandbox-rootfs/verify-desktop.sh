#!/usr/bin/env bash
# Run against a locally built amd64 image. Only the disposable test guest
# receives input. No credentials, external network or host mounts are needed.
set -euo pipefail
image=${1:?Usage: verify-desktop.sh IMAGE}
docker run --rm --pull never --platform linux/amd64 --network none \
  --cpus 1 --memory 512m --memory-swap 512m --pids-limit 180 \
  --entrypoint /bin/sh -i "$image" -eu <<'GUEST'
desk=/usr/local/bin/everstack-desktop
test -x "$desk"
d() { "$desk" "$@"; }
[ "$(id -u)" = 0 ]
[ "$(d status)" = stopped ]
[ "$(d start)" = ready ]
[ "$(d start)" = ready ]
[ "$(d status)" = ready ]
[ "$(d input getdisplaygeometry)" = "1440 900" ]
[ "$(pgrep -xc Xvfb)" = 1 ]
for command in Xvfb openbox xterm; do
  test "$(ps -C "$command" -o user= | xargs)" = sandbox
done
test -z "$(ss -H -ltn)"
d capture jpeg 80 | base64 -d >/tmp/screen.jpeg
d capture png 80 | base64 -d >/tmp/screen.png
/usr/bin/python3 -I - <<'PY'
from PIL import Image
import os
for fmt in ("jpeg", "png"):
    path = "/tmp/screen." + fmt
    with Image.open(path) as image:
        assert image.size == (1440, 900) and image.format == fmt.upper()
        assert 0 < os.path.getsize(path) <= 750000
        image.verify()
PY
d input mousemove 324 242 click 1
EVS_DESKTOP_INPUT="printf '%s' 'draw-check-72' > /workspace/from-desktop" "$desk" type
d input key --clearmodifiers Return
for i in 1 2 3 4 5; do test -s /workspace/from-desktop && break; sleep .5; done
test "$(cat /workspace/from-desktop)" = draw-check-72
d input mousemove 55 45 click --repeat 2 4
d input mousemove 110 122 mousedown 1 mousemove 213 224 mouseup 1
if d capture raw 0 >/dev/null 2>&1; then exit 1; fi
test -z "$(ss -H -ltn)"
for bin in node npm python3 pip3 deno go rustc cargo ruby; do command -v "$bin" >/dev/null; done
echo 'Desktop, input, frame formats and offline template checks passed.'
GUEST
