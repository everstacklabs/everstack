#!/bin/sh
# Convert the sandbox-rootfs OCI image into an ext4 filesystem file.
#
# Env:
#   SANDBOX_ROOTFS_IMAGE — image ref (e.g. ghcr.io/everstacklabs/sandbox-rootfs:latest)
#   OUTPUT_PATH          — where to write the ext4 (e.g. /output/base.ext4)
#   ROOTFS_SIZE_MB       — optional, default 2048
#   REGISTRY_AUTH_FILE   — optional, path to docker-config JSON for private pulls
#
# Idempotent: if OUTPUT_PATH exists and matches the image digest, skip.

set -eu

: "${SANDBOX_ROOTFS_IMAGE:?must set SANDBOX_ROOTFS_IMAGE}"
: "${OUTPUT_PATH:?must set OUTPUT_PATH}"
SIZE_MB="${ROOTFS_SIZE_MB:-2048}"

DIGEST_FILE="${OUTPUT_PATH}.digest"
WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

# Resolve current digest of the image.
AUTH_ARGS=""
if [ -n "${REGISTRY_AUTH_FILE:-}" ] && [ -f "${REGISTRY_AUTH_FILE}" ]; then
  AUTH_ARGS="--authfile ${REGISTRY_AUTH_FILE}"
fi

echo "[rootfs-converter] Resolving digest for ${SANDBOX_ROOTFS_IMAGE}..."
CURRENT_DIGEST="$(skopeo inspect ${AUTH_ARGS} --format '{{.Digest}}' "docker://${SANDBOX_ROOTFS_IMAGE}")"

if [ -f "$DIGEST_FILE" ] && [ -f "$OUTPUT_PATH" ]; then
  SAVED_DIGEST="$(cat "$DIGEST_FILE")"
  if [ "$SAVED_DIGEST" = "$CURRENT_DIGEST" ]; then
    echo "[rootfs-converter] Rootfs is up-to-date ($CURRENT_DIGEST). Skipping rebuild."
    exit 0
  fi
  echo "[rootfs-converter] Digest changed: $SAVED_DIGEST -> $CURRENT_DIGEST. Rebuilding."
fi

echo "[rootfs-converter] Downloading image filesystem..."
mkdir -p "$WORK_DIR/image" "$WORK_DIR/rootfs"
skopeo copy ${AUTH_ARGS} "docker://${SANDBOX_ROOTFS_IMAGE}" "oci:${WORK_DIR}/image:img"

# Find each layer tarball and extract in order (oci-layout index points to the
# manifest; manifest lists layer digests).
MANIFEST_DIGEST="$(skopeo inspect "oci:${WORK_DIR}/image:img" --format '{{.Digest}}' | sed 's/sha256://')"
# skopeo copy already writes blobs to image/blobs/sha256/<digest>; we just need
# the layer order from the manifest. Use jq-free awk parse: skopeo inspect gives
# LayersData as JSON array we can crack open.
skopeo inspect "oci:${WORK_DIR}/image:img" > "$WORK_DIR/inspect.json"

# Extract layer digests in order (without jq). Works because LayersData entries
# are objects with "Digest":"sha256:xxx".
LAYERS="$(sed -n 's/.*"Digest"[[:space:]]*:[[:space:]]*"\(sha256:[a-f0-9]*\)".*/\1/p' "$WORK_DIR/inspect.json" | tail -n +2)"

echo "[rootfs-converter] Extracting $(echo "$LAYERS" | wc -l) layers..."
for layer in $LAYERS; do
  blob_path="$WORK_DIR/image/blobs/$(echo "$layer" | tr ':' '/')"
  if [ ! -f "$blob_path" ]; then
    echo "[rootfs-converter] Missing blob: $blob_path" >&2
    exit 1
  fi
  # Detect compression and extract. Ubuntu layers are usually gzipped.
  case "$(file -b --mime-type "$blob_path" 2>/dev/null || echo unknown)" in
    application/gzip|application/x-gzip)
      tar -xzf "$blob_path" -C "$WORK_DIR/rootfs" ;;
    *)
      # Best-effort: try gzip first, then plain tar.
      tar -xzf "$blob_path" -C "$WORK_DIR/rootfs" 2>/dev/null \
        || tar -xf "$blob_path" -C "$WORK_DIR/rootfs"
      ;;
  esac
done

echo "[rootfs-converter] Creating ${SIZE_MB}MB ext4 image..."
dd if=/dev/zero of="${OUTPUT_PATH}.tmp" bs=1M count="$SIZE_MB" status=none
mkfs.ext4 -q -F "${OUTPUT_PATH}.tmp"

echo "[rootfs-converter] Copying filesystem into ext4..."
# Use debugfs for mountless write (avoids needing CAP_SYS_ADMIN / loopback).
# mke2fs + e2fsprogs supports -d DIR to populate at creation time.
rm -f "${OUTPUT_PATH}.tmp"
mkfs.ext4 -q -F -d "$WORK_DIR/rootfs" -L everstack-rootfs "${OUTPUT_PATH}.tmp" "${SIZE_MB}M"

mv "${OUTPUT_PATH}.tmp" "$OUTPUT_PATH"
echo "$CURRENT_DIGEST" > "$DIGEST_FILE"

echo "[rootfs-converter] Done. Wrote $(du -h "$OUTPUT_PATH" | cut -f1) to $OUTPUT_PATH"
echo "[rootfs-converter] Digest: $CURRENT_DIGEST"
