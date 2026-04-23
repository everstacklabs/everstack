#!/bin/sh
# Convert the sandbox-rootfs OCI image into an ext4 filesystem file.
#
# Env:
#   SANDBOX_ROOTFS_IMAGE — image ref (e.g. ghcr.io/everstacklabs/sandbox-rootfs:latest)
#   OUTPUT_PATH          — where to write the ext4 (e.g. /output/base.ext4)
#   ROOTFS_SIZE_MB       — optional, default 2048
#   DOCKER_CONFIG        — optional, dir containing config.json for private pulls
#
# Idempotent: if OUTPUT_PATH exists and matches the image digest, skip.

set -eu

: "${SANDBOX_ROOTFS_IMAGE:?must set SANDBOX_ROOTFS_IMAGE}"
: "${OUTPUT_PATH:?must set OUTPUT_PATH}"
SIZE_MB="${ROOTFS_SIZE_MB:-2048}"

# Debug: test basic connectivity before we hand off to crane.
echo "[rootfs-converter] Connectivity check — curl ghcr.io/v2/"
if ! curl -vsSf --max-time 15 https://ghcr.io/v2/ 2>&1 | tail -30; then
  echo "[rootfs-converter] WARN: curl also failed — likely node-level network issue"
fi

# Show resolved DNS
echo "[rootfs-converter] DNS:"
getent hosts ghcr.io || true
# Check IPv6
echo "[rootfs-converter] IPv6 route:"
ip -6 route get 2606:4700::6810:67cd 2>/dev/null || echo "  no IPv6 route"

# Prefer IPv4 — some providers have broken IPv6 egress to ghcr.io.
export GODEBUG=netdns=go+v4


DIGEST_FILE="${OUTPUT_PATH}.digest"
WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

# Resolve current digest with retry — ghcr.io occasionally flaps TLS.
resolve_digest() {
  for attempt in 1 2 3 4 5; do
    if out="$(crane digest "$SANDBOX_ROOTFS_IMAGE" 2>&1)"; then
      echo "$out"
      return 0
    fi
    echo "[rootfs-converter] digest attempt ${attempt} failed: $out" >&2
    sleep $((attempt * 2))
  done
  return 1
}

echo "[rootfs-converter] Resolving digest for ${SANDBOX_ROOTFS_IMAGE}..."
CURRENT_DIGEST="$(resolve_digest)"
echo "[rootfs-converter] Current digest: $CURRENT_DIGEST"

if [ -f "$DIGEST_FILE" ] && [ -f "$OUTPUT_PATH" ]; then
  SAVED_DIGEST="$(cat "$DIGEST_FILE")"
  if [ "$SAVED_DIGEST" = "$CURRENT_DIGEST" ]; then
    echo "[rootfs-converter] Rootfs is up-to-date. Skipping rebuild."
    exit 0
  fi
  echo "[rootfs-converter] Digest changed: $SAVED_DIGEST -> $CURRENT_DIGEST. Rebuilding."
fi

echo "[rootfs-converter] Exporting image filesystem..."
mkdir -p "$WORK_DIR/rootfs"
# crane export flattens all layers into a single tar. We stream-extract directly.
crane export "$SANDBOX_ROOTFS_IMAGE" - | tar -xf - -C "$WORK_DIR/rootfs"

echo "[rootfs-converter] Creating ${SIZE_MB}MB ext4 image..."
# mkfs.ext4 -d populates the filesystem at creation time, no loopback needed.
mkfs.ext4 -q -F -d "$WORK_DIR/rootfs" -L everstack-rootfs "${OUTPUT_PATH}.tmp" "${SIZE_MB}M"

mv "${OUTPUT_PATH}.tmp" "$OUTPUT_PATH"
echo "$CURRENT_DIGEST" > "$DIGEST_FILE"

echo "[rootfs-converter] Done. Wrote $(du -h "$OUTPUT_PATH" | cut -f1) to $OUTPUT_PATH"
echo "[rootfs-converter] Digest: $CURRENT_DIGEST"
