# rootfs-converter — converts an OCI image filesystem to an ext4 file
#
# Used as an init container in the firecracker-agent DaemonSet. Pulls the
# sandbox-rootfs image at runtime via crane, exports its filesystem, and
# writes an ext4 image to the hostPath the agent reads from.
#
# crane (from go-containerregistry) handles auth via Docker config JSON
# mounted at /.docker/config.json.

FROM alpine:3.20

ARG CRANE_VERSION=v0.20.2
ARG TARGETARCH

RUN apk add --no-cache \
    e2fsprogs \
    tar \
    ca-certificates \
    coreutils \
    curl \
    file

# Install crane (static binary, multi-arch).
RUN set -eux; \
    case "${TARGETARCH:-amd64}" in \
      amd64) crane_arch="x86_64" ;; \
      arm64) crane_arch="arm64" ;; \
      *) echo "unsupported arch: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    curl -fsSL "https://github.com/google/go-containerregistry/releases/download/${CRANE_VERSION}/go-containerregistry_Linux_${crane_arch}.tar.gz" \
      | tar -xz -C /usr/local/bin crane; \
    crane version

COPY entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
