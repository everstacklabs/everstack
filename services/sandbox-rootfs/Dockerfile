# Firecracker guest rootfs — Ubuntu 22.04 + sandbox-agent
#
# This image's filesystem IS the rootfs that boots inside every Firecracker
# microVM. An init container in the firecracker-agent DaemonSet pulls this
# image, exports its filesystem, and converts it to ext4 at pod startup.
#
# Build:
#   docker build -f services/sandbox-rootfs/Dockerfile -t ghcr.io/everstacklabs/sandbox-rootfs:latest .

# --- Stage 1: Build the sandbox-agent binary ---
FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} \
    go build -o /sandbox-agent ./cmd/sandbox-agent/

# --- Stage 2: Guest rootfs ---
FROM ubuntu:22.04

# Minimal set — keep the image small, VMs boot faster.
RUN apt-get update && apt-get install -y --no-install-recommends \
    systemd \
    systemd-sysv \
    ca-certificates \
    iproute2 \
    curl \
    openssh-server \
    python3 \
  && rm -rf /var/lib/apt/lists/* /var/cache/apt/*

# Guest agent binary
COPY --from=builder /sandbox-agent /usr/local/bin/sandbox-agent

# Systemd unit — starts the agent as soon as the kernel loads vsock.
COPY <<'EOF' /etc/systemd/system/sandbox-agent.service
[Unit]
Description=Everstack Sandbox Agent (vsock RPC)
After=systemd-modules-load.service
Wants=systemd-modules-load.service

[Service]
Type=simple
ExecStart=/usr/local/bin/sandbox-agent
Restart=always
RestartSec=1
StandardOutput=journal
StandardError=journal
User=root

[Install]
WantedBy=multi-user.target
EOF

RUN systemctl enable sandbox-agent.service

# Ensure vsock modules load at boot
COPY <<'EOF' /etc/modules-load.d/vsock.conf
vsock
vmw_vsock_virtio_transport
EOF

# Workspace directory the agent writes to
RUN mkdir -p /trooper && chmod 777 /trooper

# Serial console for Firecracker
RUN systemctl enable serial-getty@ttyS0.service

# Disable some services we don't need inside a microVM
RUN systemctl mask \
    apt-daily.service \
    apt-daily-upgrade.service \
    systemd-timesyncd.service

# Root password for debug (remove in production)
RUN echo "root:firecracker" | chpasswd

# Marker so we can see what version is in the image
ARG VERSION=dev
RUN echo "$VERSION" > /etc/everstack-rootfs-version
