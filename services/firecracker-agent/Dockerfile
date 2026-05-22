# Firecracker Agent — standalone gRPC service for managing microVMs
#
# Build:
#   docker build -t ghcr.io/everstacklabs/firecracker-agent:latest -f services/firecracker-agent/Dockerfile .
#
# Run (requires --privileged and /dev/kvm):
#   docker run --privileged --device=/dev/kvm -p 9090:9090 ghcr.io/everstacklabs/firecracker-agent:latest

FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS builder

RUN apk add --no-cache git

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} \
    go build -o /firecracker-agent ./services/firecracker-agent/

FROM alpine:3.20

# util-linux provides nsenter, which fcagent uses to enter PID 1's
# namespaces and shell out to the host's systemd-run / systemctl.
# That path is how every firecracker VM is launched into a host-side
# transient scope (host_scope.go), so its lifetime decouples from
# fcagent's pod cgroup and survives pod replacement / OOM / helm
# rollouts. Without util-linux installed here, every VM Create
# would fail with "exec: nsenter: not found."
RUN apk add --no-cache ca-certificates iptables iproute2 util-linux

COPY --from=builder /firecracker-agent /usr/local/bin/firecracker-agent

EXPOSE 9090

ENTRYPOINT ["/usr/local/bin/firecracker-agent"]
