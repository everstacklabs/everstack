package sandbox

// interactiveShellScript is the POSIX sh that picks a console shell inside a
// sandbox whose backend execs the command verbatim (Docker, Kubernetes, the
// SSH proxy). It mirrors the Firecracker guest agent: the current user's
// passwd shell, else zsh, else bash, else sh, always as a login shell so
// the image's profile and rc files (prompt, history, completion) load. It
// needs nothing beyond sh: getent and awk are optional, nologin/false are
// skipped, and it bottoms out at /bin/sh.
const interactiveShellScript = `u=$(id -un 2>/dev/null)
s=
if [ -n "$u" ]; then
  s=$(getent passwd "$u" 2>/dev/null | cut -d: -f7)
  [ -n "$s" ] || s=$(awk -F: -v u="$u" '$1 == u { print $7 }' /etc/passwd 2>/dev/null)
fi
for c in "$s" /usr/bin/zsh /bin/zsh /usr/bin/bash /bin/bash; do
  case "$c" in */nologin | */false) continue ;; /*) ;; *) continue ;; esac
  [ -f "$c" ] && [ -x "$c" ] && exec "$c" -l
done
exec /bin/sh -l`

// InteractiveShellCommand returns the argv for an interactive console shell
// in a sandbox (see interactiveShellScript). The shell owns its prompt: the
// images ship one in /etc/everstack/shell.{zsh,bash}, so callers must not
// inject PS1.
func InteractiveShellCommand() []string {
	return []string{"/bin/sh", "-c", interactiveShellScript}
}
