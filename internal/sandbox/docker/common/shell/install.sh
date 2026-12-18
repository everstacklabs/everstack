#!/bin/sh
# Installs the Everstack interactive shell setup into a sandbox image.
#
# Usage (as root, at image build time): sh install.sh <login-user>
#
# Every sandbox image (the Firecracker rootfs and the Docker images) runs
# this same script, so the shells they ship behave identically. It expects
# zsh, zsh-autosuggestions and zsh-syntax-highlighting to be installed
# already, and works without them (the bash prompt still applies).
set -eu

user="$1"
src=$(cd "$(dirname "$0")" && pwd)

install -d -m 0755 /etc/everstack
install -m 0644 "$src/shell.zsh" /etc/everstack/shell.zsh
install -m 0644 "$src/shell.bash" /etc/everstack/shell.bash
install -m 0644 "$src/coding-agent.sh" /etc/everstack/coding-agent.sh

if [ -d /etc/zsh ]; then
	# System-wide, so it applies even when $HOME is an empty tmpfs (Docker
	# sandboxes run with HOME=/workspace). ~/.zshrc runs later and wins.
	cat >>/etc/zsh/zshrc <<'EOF'

# Everstack: prompt, history, completion and plugins.
[[ -r /etc/everstack/shell.zsh ]] && source /etc/everstack/shell.zsh
EOF
	# No new-user wizard on a first shell with no ~/.zshrc, and no global
	# compinit from the distro zshrc; shell.zsh runs compinit itself.
	cat >>/etc/zsh/zshenv <<'EOF'

# Everstack: skip the new-user wizard and the distro's global compinit.
zsh-newuser-install() { :; }
skip_global_compinit=1
EOF
	# Login zsh skips /etc/profile, so it would miss what the images put in
	# /etc/profile.d (the rootfs's npm-global prefix and PATH, for one).
	# Source those snippets the way a login bash does, so both shells start
	# with the same environment.
	cat >>/etc/zsh/zprofile <<'EOF'

# Everstack: same login environment as bash (/etc/profile.d snippets).
for _evs_profile in /etc/profile.d/*.sh(N); do
  [[ -r $_evs_profile ]] && emulate sh -c 'source "$_evs_profile"'
done
unset _evs_profile
EOF
fi

bash_hook='
# Everstack: prompt (the distro ~/.bashrc resets PS1, so this runs last).
[ -r /etc/everstack/shell.bash ] && . /etc/everstack/shell.bash'
printf '%s\n' "$bash_hook" >>/etc/bash.bashrc
printf '%s\n' "$bash_hook" >>/etc/skel/.bashrc

zshrc_stub='# Everstack sets up the prompt, history, completion and plugins in
# /etc/everstack/shell.zsh, which runs before this file. Add your own
# settings here; they take precedence.'
[ -e /etc/skel/.zshrc ] || printf '%s\n' "$zshrc_stub" >/etc/skel/.zshrc

home=$(getent passwd "$user" | cut -d: -f6)
if [ -n "$home" ] && [ -d "$home" ]; then
	if [ -f "$home/.bashrc" ]; then
		printf '%s\n' "$bash_hook" >>"$home/.bashrc"
	fi
	if [ ! -e "$home/.zshrc" ]; then
		printf '%s\n' "$zshrc_stub" >"$home/.zshrc"
		chown "$user:" "$home/.zshrc"
	fi
fi

zsh_bin=$(command -v zsh || true)
if [ -n "$zsh_bin" ]; then
	usermod -s "$zsh_bin" "$user"
fi
