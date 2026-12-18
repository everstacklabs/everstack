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
COPY build/run-with-retry.sh ./build/run-with-retry.sh
RUN ./build/run-with-retry.sh go mod download

COPY cmd/sandbox-agent/ ./cmd/sandbox-agent/
COPY internal/sandbox/firecracker/shellframe/ ./internal/sandbox/firecracker/shellframe/
COPY internal/sandbox/toolbox/ ./internal/sandbox/toolbox/
COPY internal/sandbox/servicelink/ ./internal/sandbox/servicelink/

ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} \
    go build -o /sandbox-agent ./cmd/sandbox-agent/

# --- Stage 2: Guest rootfs ---
FROM ubuntu:22.04

# Base VM tooling. Users land as a normal sandbox user, with passwordless sudo
# for package management and development workflows.
#
# The network-debug bundle (wget, iputils-ping, iputils-tracepath, dnsutils,
# netcat-openbsd, jq) is here because every debug session that *doesn't*
# have these turns into a five-minute apt detour — and the line-based shell
# makes pasting multi-step install sequences flaky. Cost: ~10MB on a rootfs
# that's already hundreds of MB. The win is that "curl/ping/dig/nc just work"
# is the documented contract.
RUN apt-get update && apt-get install -y --no-install-recommends \
    systemd \
    systemd-sysv \
    ca-certificates \
    iproute2 \
    iptables \
    curl \
    wget \
    iputils-ping \
    iputils-tracepath \
    dnsutils \
    netcat-openbsd \
    jq \
    unzip \
    git \
    haveged \
    sudo \
    openssh-server \
    tmux \
    zsh \
    zsh-autosuggestions \
    zsh-syntax-highlighting \
    docker.io \
    python3 \
    python3-pip \
    python-is-python3 \
  && rm -rf /var/lib/apt/lists/* /var/cache/apt/*

# Node.js: modern LTS from NodeSource, NOT Ubuntu 22.04's apt `nodejs`
# (which is 12.22.9, EOL since 2022). Node 12 breaks anything built with
# a current toolchain: e.g. `npx vite` dies with `SyntaxError: Unexpected
# token '.'` because Vite's bundle uses optional chaining /
# `Module.enableCompileCache?.()` that the v12 parser can't read. We pin
# Node 22 (current LTS) via NodeSource so the sandbox matches what users
# develop against locally.
#
# corepack (bundled with Node) provides pnpm + yarn shims system-wide with
# no global npm write, so `pnpm install` / `npx vite` work out of the box.
RUN curl -fsSL https://deb.nodesource.com/setup_22.x | bash - \
  && apt-get install -y --no-install-recommends nodejs \
  && rm -rf /var/lib/apt/lists/* /var/cache/apt/* \
  && corepack enable \
  && corepack prepare pnpm@latest yarn@stable --activate \
  && node --version && npm --version && pnpm --version

# Deno: the third supported isolated-function runtime. Deno ships a single
# self-contained static binary (no runtime deps), so we just drop the
# pinned release on PATH system-wide — `deno run` then works for every
# user and for the function wrapper. TARGETARCH is re-declared here because
# ARGs don't cross stage boundaries; it maps to Deno's release arch names.
ARG TARGETARCH
ARG DENO_VERSION=v2.1.4
RUN set -eux; \
    case "${TARGETARCH:-amd64}" in \
      amd64) DENO_ARCH=x86_64-unknown-linux-gnu ;; \
      arm64) DENO_ARCH=aarch64-unknown-linux-gnu ;; \
      *) echo "unsupported TARGETARCH: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    curl -fsSL "https://github.com/denoland/deno/releases/download/${DENO_VERSION}/deno-${DENO_ARCH}.zip" -o /tmp/deno.zip; \
    unzip -o /tmp/deno.zip -d /usr/local/bin; \
    rm -f /tmp/deno.zip; \
    chmod +x /usr/local/bin/deno; \
    deno --version

# Guest agent binary
COPY --from=builder /sandbox-agent /usr/local/bin/sandbox-agent

# Systemd unit — starts the agent as soon as the kernel loads vsock.
#
# KillMode=process is load-bearing. Default control-group mode means
# systemd sends SIGTERM to EVERY process in the unit's cgroup when
# sandbox-agent stops — including the tmux server that the agent
# spawned via `tmux new-session -A -d`. Result: every sandbox-agent
# restart (an OOM kill, a panic, even a `systemctl restart`) wipes
# every active user shell in the VM. tmux's whole job is to survive
# disconnects; with the default kill mode it can't even survive its
# parent restarting.
#
# With KillMode=process, only the main agent process gets the signal.
# The daemonized tmux server, which lives at a known socket path
# (/var/run/tmux-sandbox by sandbox-agent's convention), survives
# untouched. After sandbox-agent respawns, it re-attaches to the
# same socket and the user's sessions are right where they left them.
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
KillMode=process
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

# Workspace directory and non-root login user.
RUN useradd -m -s /bin/bash sandbox \
  && usermod -aG sudo,docker sandbox \
  && echo "sandbox ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/90-sandbox \
  && chmod 0440 /etc/sudoers.d/90-sandbox \
  && mkdir -p /workspace \
  && chown sandbox:sandbox /workspace \
  && chmod 775 /workspace

# Per-user npm global prefix so `npm install -g <pkg>` works WITHOUT sudo.
# NodeSource installs node into /usr, whose global module dir
# (/usr/lib/node_modules) is root-only, so `npm i -g pnpm` as the sandbox
# user fails with `EACCES ... mkdir '/usr/local/lib/node_modules'`, which is
# exactly what users hit. Pointing npm's prefix at ~/.npm-global and putting
# its bin on PATH makes global installs land in a user-writable place. The
# env vars go in /etc/profile.d (login shells) and /home/sandbox/.bashrc
# (the interactive non-login shells tmux panes use), so both paths agree.
RUN install -d -o sandbox -g sandbox -m 0755 /home/sandbox/.npm-global \
  && printf 'export NPM_CONFIG_PREFIX="$HOME/.npm-global"\nexport PATH="$HOME/.npm-global/bin:$PATH"\n' \
       > /etc/profile.d/90-npm-global.sh \
  && chmod 0644 /etc/profile.d/90-npm-global.sh \
  && printf '\n# Everstack: user-writable npm global prefix (no sudo for `npm i -g`)\nexport NPM_CONFIG_PREFIX="$HOME/.npm-global"\nexport PATH="$HOME/.npm-global/bin:$PATH"\n' \
       >> /home/sandbox/.bashrc

# Coding agents: Claude Code, Codex, OpenCode, Pi, Cursor CLI, Kilo Code,
# Droid, Gemini CLI and Amp, ready on PATH like Railway and Daytona ship
# them. A sandbox created with `coding_agent` starts one of them in its
# first console shell (internal/sandbox/coding_agents.go and the hook in
# internal/sandbox/docker/common/shell/coding-agent.sh).
#
# Installed as the sandbox user into its home (~/.local/bin, ~/.npm-global,
# ~/.opencode/bin, ~/.amp/bin) with each vendor's own installer, so every
# CLI can update itself without sudo. npm packages and Claude Code are
# pinned; the other native installers take no version and fetch their
# latest release, so /etc/everstack-coding-agents records what landed.
# Measured 2026-12-06 on linux/amd64: about 2.9 GiB in total, which is why
# rootfsConverter.sizeMB must grow with the digest pin that ships this.
#
# The --version calls create per-user state (Claude Code writes a machineID
# and userID to ~/.claude.json). That state is deleted at the end so no two
# sandboxes share an identity and each agent starts fresh.
ARG CLAUDE_CODE_VERSION=2.1.337
ARG CODEX_VERSION=0.174.0
ARG PI_VERSION=1.8.0
ARG KILO_VERSION=7.8.40
ARG GEMINI_CLI_VERSION=0.72.0
USER sandbox
RUN set -eux; \
    export HOME=/home/sandbox NPM_CONFIG_PREFIX=/home/sandbox/.npm-global; \
    export PATH="$HOME/.local/bin:$HOME/.npm-global/bin:$HOME/.opencode/bin:$HOME/.amp/bin:$PATH"; \
    cd "$HOME"; \
    curl -fsSL https://claude.ai/install.sh | bash -s "${CLAUDE_CODE_VERSION}"; \
    npm install -g --no-fund --no-audit \
      "@openai/codex@${CODEX_VERSION}" \
      "@kilocode/cli@${KILO_VERSION}" \
      "@google/gemini-cli@${GEMINI_CLI_VERSION}"; \
    npm install -g --no-fund --no-audit --ignore-scripts \
      "@earendil-works/pi-coding-agent@${PI_VERSION}"; \
    curl -fsSL https://opencode.ai/install | bash; \
    curl -fsS https://cursor.com/install | bash; \
    curl -fsSL https://app.factory.ai/cli | sh; \
    curl -fsSL https://ampcode.com/install.sh | bash; \
    for bin in claude codex opencode pi cursor-agent kilo droid gemini amp; do \
      printf '%s\t%s\n' "$bin" "$("$bin" --version 2>/dev/null | tail -n 1)"; \
    done > /tmp/coding-agents; \
    cut -f2 /tmp/coding-agents | grep -qx '' && { cat /tmp/coding-agents; echo "a coding agent did not report a version" >&2; exit 1; }; \
    rm -rf "$HOME/.claude" "$HOME/.claude.json" "$HOME/.codex" "$HOME/.gemini" \
      "$HOME/.cursor" "$HOME/.config/kilo" "$HOME/.config/opencode" \
      "$HOME/.local/share/kilo" "$HOME/.local/share/opencode" \
      "$HOME/.local/state" "$HOME/.cache" "$HOME/.npm"
USER root
RUN install -m 0644 /tmp/coding-agents /etc/everstack-coding-agents \
  && rm -f /tmp/coding-agents \
  && printf 'export PATH="$HOME/.local/bin:$HOME/.opencode/bin:$HOME/.amp/bin:$PATH"\n' \
       > /etc/profile.d/91-coding-agents.sh \
  && chmod 0644 /etc/profile.d/91-coding-agents.sh \
  && printf '\n# Everstack: coding agent CLIs installed in the home directory\nexport PATH="$HOME/.local/bin:$HOME/.opencode/bin:$HOME/.amp/bin:$PATH"\n' \
       >> /home/sandbox/.bashrc

# Stable guest-side hostname. kubelet overwrites /etc/hostname at
# container-start time with the pod's name (e.g.
# "firecracker-agent-xxxxx"), which would otherwise leak through to
# every VM's bash prompt as `sandbox@firecracker-agent-xxxxx:`. The
# helm init container that prepares the rootfs also writes this
# file as a defense-in-depth; baking it here keeps direct-run / dev
# workflows aligned.
RUN echo "sandbox" > /etc/hostname

# Mouse on, so the wheel scrolls tmux history. smcup@/rmcup@ keep tmux on
# the terminal's normal screen, which leaves the terminal's own scrollback
# holding about one line, so with the mouse off (v0.1.45-7532e56) the wheel
# could not reach history at all: coding agents and long output were stuck
# on the visible screen in the console and over SSH.
#
# Dragging still selects. The web console hands primary-button drags to the
# browser (shell-terminal.tsx), so tmux never sees them. An SSH client that
# forwards the drag gets tmux's own selection, copied to the client's
# clipboard over OSC 52 (set-clipboard) on release, when tmux leaves copy mode
# again so typing reaches the shell. The terminal's own bypass (Shift-drag in
# most, Option-drag in iTerm2) still selects natively.
#
# Right-click goes to programs that use the mouse and otherwise does nothing:
# tmux's default opens its pane menu, whose one-key items (split, kill,
# respawn) the next keystroke would hit.
#
# smcup@/rmcup@ stays because the shell-log parser (shell_lines.go) is tuned
# on tmux output drawn on the normal screen.
COPY <<'TMUX' /etc/tmux.conf
set -g mouse on
set -g set-clipboard on
set -ga terminal-overrides ',*:smcup@:rmcup@'
set -g history-limit 5000
set -g default-terminal "tmux-256color"
bind -n MouseDown3Pane if -Ft= "#{mouse_any_flag}" "select-pane -t= ; send -M"
unbind -n M-MouseDown3Pane
TMUX

# Shell command audit (Phase A of the shell-logs pipeline).
#
# Every command typed in any interactive bash inside the VM —
# regardless of which tmux session or which terminal client — is
# captured to /var/log/everstack/shell-audit.log. The in-VM
# sandbox-agent tails this file in Phase B and forwards new entries
# to the host log buffer; the Logs tab consumes that buffer.
#
# Why a file on disk and not a direct IPC: a single shared file
# trivially gives us cross-tmux-session aggregation (all bashes
# write the same place), is robust to sandbox-agent restarts (just
# resumes from the last position), and is easy to inspect by hand
# during development.
#
# Format is TSV: ISO timestamp, user, bash pid, command. Tabs and
# newlines inside the command are escaped to keep the format
# unambiguous for the host-side parser.
RUN install -d -o sandbox -g sandbox -m 0755 /var/log/everstack \
  && install -o sandbox -g sandbox -m 0664 /dev/null /var/log/everstack/shell-audit.log

# Audit hook appended to /etc/bash.bashrc so it runs for both
# interactive non-login bash (the default for tmux panes after the
# first) AND login bash (via /etc/bash.bashrc being sourced from
# /etc/profile on most Ubuntu setups). The guard prevents double-
# install if a user's ~/.bashrc sources /etc/bash.bashrc explicitly.
#
# Implementation notes:
#   - PROMPT_COMMAND fires after each command, before the next prompt.
#   - `history 1` returns the last entry; we cache the entry number
#     so a bare Enter (no new history entry) doesn't duplicate the
#     previous command.
#   - $$ is the bash pid; useful for correlating an audit entry to a
#     specific terminal client when multiple users share a sandbox.
#   - Failures (e.g., disk full, dir missing) are silently dropped —
#     audit must NEVER break the user's shell.
RUN cat >> /etc/bash.bashrc <<'BASHRC'

# Everstack shell-command audit — do not edit, managed by rootfs build.
if [ -n "$BASH_VERSION" ] && [ -z "$__EVERSTACK_AUDIT_INSTALLED" ]; then
    export __EVERSTACK_AUDIT_INSTALLED=1
    __EVERSTACK_AUDIT_LAST_NUM=
    __everstack_audit() {
        local rc=$? line num cmd
        line=$(HISTTIMEFORMAT= history 1 2>/dev/null) || return $rc
        # Parse "  42  ls -la" → num=42, cmd="ls -la"
        read -r num cmd <<< "$line"
        if [ -n "$cmd" ] && [ "$num" != "$__EVERSTACK_AUDIT_LAST_NUM" ]; then
            __EVERSTACK_AUDIT_LAST_NUM=$num
            # Escape tabs/newlines so TSV stays unambiguous.
            cmd=${cmd//$'\t'/    }
            cmd=${cmd//$'\n'/\\n}
            printf '%s\t%s\t%s\t%s\n' \
                "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
                "${USER:-?}" \
                "$$" \
                "$cmd" \
                >> /var/log/everstack/shell-audit.log 2>/dev/null
        fi
        return $rc
    }
    PROMPT_COMMAND="__everstack_audit; ${PROMPT_COMMAND:-:}"
fi
BASHRC

# Interactive shell: zsh as the sandbox user's login shell, plus the shared
# prompt, history, completion and plugin setup. The same script builds the
# Docker sandbox images (internal/sandbox/docker/Dockerfile.base and
# infra/images/Dockerfile.base), so every sandbox shell looks the same. The
# prompt (bash and zsh) lives in /etc/everstack/shell.{bash,zsh}; the zsh
# side also carries a twin of the audit hook above, and login zsh sources
# /etc/profile.d like login bash, so the npm-global PATH applies to both.
# sandbox-agent opens console shells with the user's passwd shell, falling
# back to zsh, bash, then sh.
COPY internal/sandbox/docker/common/shell/ /tmp/everstack-shell/
RUN sh /tmp/everstack-shell/install.sh sandbox && rm -rf /tmp/everstack-shell

COPY <<'EOF' /etc/ssh/sshd_config.d/everstack-sandbox.conf
PermitRootLogin no
PasswordAuthentication no
PubkeyAuthentication yes
AllowUsers sandbox
EOF

# Serial console for Firecracker: MASK the interactive getty.
#
# The kernel cmdline carries `console=ttyS0`, so systemd's getty generator
# auto-instantiates serial-getty@ttyS0.service. But the host VMM does not wire
# an interactive stdin to ttyS0 (launcher.go leaves cmd.Stdin unset → /dev/null),
# so the getty blocks on dev-ttyS0.device for the full 90s DefaultTimeoutStartSec
# and prints the alarming "Timed out waiting for device /dev/ttyS0 / Dependency
# failed for Serial Getty on ttyS0" lines on every boot. We never use an
# interactive serial LOGIN (control is via the vsock/HTTP agent + SSH), and
# console OUTPUT still flows to console.log regardless of the getty. Mask (not
# disable) because the generator would re-create it; masking silences the stall.
RUN systemctl mask serial-getty@ttyS0.service

# Install the managed template runtimes and keep idle guest RAM bounded.
COPY services/sandbox-rootfs/prepare-templates.sh /tmp/prepare-templates.sh
RUN sh /tmp/prepare-templates.sh && rm /tmp/prepare-templates.sh

# No desktop runs until an authenticated client starts an opted-in session.
COPY services/sandbox-rootfs/prepare-desktop.sh /tmp/prepare-desktop.sh
RUN sh /tmp/prepare-desktop.sh && rm /tmp/prepare-desktop.sh
COPY --chmod=0755 services/sandbox-rootfs/desktop.py /usr/local/bin/everstack-desktop

# Disable services we don't need inside a microVM. snapd, multipathd,
# and the random-seed/entropy waits all add boot latency or memory in a
# VM with no hardware to manage; masking them keeps boot fast and lean.
RUN systemctl mask \
    apt-daily.service \
    apt-daily-upgrade.service \
    systemd-timesyncd.service

# Entropy. The Firecracker CI guest kernel (vmlinux-5.10.x) does not honour
# random.trust_cpu, and a microVM exposes no hardware RNG, so getrandom()
# callers can block before the kernel CRNG is seeded. The agent passes
# random.trust_cpu and attaches a virtio-rng device, but this kernel ignores
# both. haveged feeds the pool from CPU timing jitter, and the drop-in starts
# it before sysinit and systemd-random-seed so entropy is available to early
# services.
RUN mkdir -p /etc/systemd/system/haveged.service.d \
 && printf '[Unit]\nDefaultDependencies=no\nBefore=sysinit.target systemd-random-seed.service\nAfter=systemd-tmpfiles-setup-dev.service\nConflicts=shutdown.target\n' \
      > /etc/systemd/system/haveged.service.d/10-early.conf \
 && systemctl enable haveged.service

# Marker used both for human-readable provenance ("what version is this?")
# and as the idempotency key for the rootfs-converter
# init container that turns this tree into a Firecracker ext4. The
# converter skips its rebuild when the marker matches the previous run.
#
# VERSION can remain unchanged across multiple commits. Suffixing it with
# REVISION gives each build a unique marker so the converter rebuilds the
# ext4 when the image contents change.
ARG VERSION=dev
ARG REVISION=unknown
RUN echo "$VERSION-$REVISION" > /etc/everstack-rootfs-version
