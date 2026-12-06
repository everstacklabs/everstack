# Everstack: start the coding agent picked when the sandbox was created.
#
# Sourced by /etc/everstack/shell.{bash,zsh}. The host writes the agent's
# command name to /run/everstack/coding-agent before it opens a console
# shell (internal/sandbox/coding_agents.go). The first interactive shell
# that sees the file starts the agent once; later tabs are plain shells.
# Quitting the agent drops the user at the normal prompt.
#
# Guards, all required:
#   - stdin and stdout are a terminal and we are inside tmux, so the
#     sandbox-agent's warmup (`<shell> -lic 'exit 0'`, no TTY, no tmux)
#     and non-interactive commands never start a TUI;
#   - the name is a bare lowercase word and resolves on PATH;
#   - an atomic mkdir under the user's state dir, so two tabs opening at
#     once start it only once, and only once per sandbox.
_evs_launch_coding_agent() {
	[ -t 0 ] && [ -t 1 ] && [ -n "${TMUX:-}" ] || return 0
	[ -r /run/everstack/coding-agent ] || return 0
	_evs_agent=$(head -n 1 /run/everstack/coding-agent 2>/dev/null)
	case "$_evs_agent" in
	'' | *[!a-z0-9_-]*)
		unset _evs_agent
		return 0
		;;
	esac
	if ! command -v "$_evs_agent" >/dev/null 2>&1; then
		unset _evs_agent
		return 0
	fi
	_evs_state="${XDG_STATE_HOME:-$HOME/.local/state}/everstack"
	if ! mkdir -p "$_evs_state" 2>/dev/null || ! mkdir "$_evs_state/coding-agent-launched" 2>/dev/null; then
		unset _evs_agent _evs_state
		return 0
	fi
	printf '\nStarting %s. Quit it for a shell; type %s to start it again.\n\n' "$_evs_agent" "$_evs_agent"
	"$_evs_agent"
	unset _evs_agent _evs_state
}
