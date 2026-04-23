# rootfs-converter — converts an OCI image filesystem to an ext4 file
#
# Used as an init container in the firecracker-agent DaemonSet. Pulls the
# sandbox-rootfs image at runtime, exports its filesystem, and writes an
# ext4 image to the hostPath the agent reads from.
#
# Runtime: expects SANDBOX_ROOTFS_IMAGE + OUTPUT_PATH env vars, and a writable
# mount where OUTPUT_PATH lives.

FROM alpine:3.20

# e2fsprogs provides mkfs.ext4; skopeo pulls OCI images; we untar locally.
RUN apk add --no-cache \
    e2fsprogs \
    skopeo \
    tar \
    ca-certificates \
    coreutils

COPY entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
