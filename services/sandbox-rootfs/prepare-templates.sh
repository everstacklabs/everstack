#!/bin/sh
# The managed Linux templates share one bootable guest. Verify every
# advertised runtime before publishing it under the corresponding tags.
set -eu
export DEBIAN_FRONTEND=noninteractive
apt-get -o Dir::Etc::sourceparts=- -o APT::Update::Error-Mode=any update
apt-get -o Dir::Etc::sourceparts=- install -y --no-install-recommends \
  golang-go rustc cargo ruby build-essential
rm -rf /var/lib/apt/lists/* /var/cache/apt/archives/*
for tool in node npm python3 pip3 deno go rustc cargo ruby; do
  command -v "$tool" >/dev/null
done

# On Nano the journal lives in tmpfs, competing with user processes.
# Limit its footprint and keep background package jobs off the boot path.
mkdir -p /etc/systemd/journald.conf.d
cat >/etc/systemd/journald.conf.d/everstack.conf <<'EOF'
[Journal]
RuntimeMaxUse=8M
RuntimeMaxFileSize=2M
EOF
systemctl mask apt-daily.timer apt-daily-upgrade.timer
systemctl disable docker.service docker.socket containerd.service
systemctl mask docker.service docker.socket
test ! -L /etc/systemd/system/multi-user.target.wants/containerd.service
test "$(readlink /etc/systemd/system/docker.service)" = /dev/null
test "$(readlink /etc/systemd/system/docker.socket)" = /dev/null
