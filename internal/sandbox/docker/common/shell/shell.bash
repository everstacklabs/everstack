# Everstack interactive bash setup: the zsh prompt from shell.zsh, for the
# bash fallback.
#
# Installed as /etc/everstack/shell.bash and sourced from /etc/bash.bashrc
# and from the end of ~/.bashrc (the distro's ~/.bashrc resets PS1 after
# /etc/bash.bashrc runs). Safe to source more than once.

case $- in *i*) ;; *) return 0 ;; esac
[ -n "$BASH_VERSION" ] || return 0

[ -n "${LC_ALL:-${LC_CTYPE:-$LANG}}" ] || export LANG=C.UTF-8
shopt -q login_shell && export SHELL="$BASH"

export NPM_CONFIG_PREFIX="${NPM_CONFIG_PREFIX:-$HOME/.npm-global}"
case ":$PATH:" in
  *":$NPM_CONFIG_PREFIX/bin:"*) ;;
  *) export PATH="$NPM_CONFIG_PREFIX/bin:$PATH" ;;
esac

if [ -z "$__evs_marker" ]; then
  case "$(locale charmap 2>/dev/null)" in
    UTF-8) __evs_marker='❯' ;;
    *) __evs_marker='>' ;;
  esac
fi

# Prompt: one line, no user@host. The directory in blue (home as ~), the
# git branch dimmed when inside a repo, then a green marker that turns red
# after a non-zero exit, with a blank line before every prompt but the
# first. Same look as shell.zsh.
#
# Every escape sits inside \[ \] (or \001..\002, which is what \[ \] become)
# so readline knows the prompt's printed width and redraws, wraps and erases
# correctly: backspace stops at the end of the prompt. The branch and marker
# are plain variables: PS1 expands them once, so a branch name cannot inject
# escapes or commands. \w itself is quoted by bash before expansion.
__evs_prompt() {
  local rc=$?
  if [ -n "$__evs_prompted" ]; then
    printf '\n'
  else
    __evs_prompted=1
  fi
  __evs_ps_branch=
  local d=$PWD b
  while :; do
    if [ -e "$d/.git" ]; then
      b=$(command git symbolic-ref --quiet --short HEAD 2>/dev/null ||
        command git rev-parse --short HEAD 2>/dev/null)
      [ -n "$b" ] && __evs_ps_branch=" "$'\001\e[90m\002'"$b"$'\001\e[39m\002'
      break
    fi
    if [ "$d" = / ] || [ -z "$d" ]; then break; fi
    d=${d%/*}
    [ -n "$d" ] || d=/
  done
  if [ "$rc" -eq 0 ]; then
    __evs_ps_mark=$'\001\e[32m\002'"$__evs_marker"$'\001\e[39m\002'
  else
    __evs_ps_mark=$'\001\e[31m\002'"$__evs_marker"$'\001\e[39m\002'
  fi
  return $rc
}

# Runs first so it sees the real exit status, then hands it on to whatever
# else is in PROMPT_COMMAND (the rootfs audit hook reads it too).
case "${PROMPT_COMMAND:-}" in
  *__evs_prompt*) ;;
  *) PROMPT_COMMAND="__evs_prompt${PROMPT_COMMAND:+;$PROMPT_COMMAND}" ;;
esac

PS1='\[\e[34m\]\w\[\e[39m\]${__evs_ps_branch} ${__evs_ps_mark} '

# Start the coding agent picked at sandbox create, once, in the first
# console shell (see /etc/everstack/coding-agent.sh).
case $- in
  *i*)
    if [ -r /etc/everstack/coding-agent.sh ] && [ -r /run/everstack/coding-agent ]; then
      . /etc/everstack/coding-agent.sh
      _evs_launch_coding_agent
    fi
    ;;
esac
