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

# Directory as zsh's %(5~|%-1~/…/%3~|%~): home becomes ~, and paths with
# five or more parts keep the first part and the last three.
__evs_dir() {
  local p=$PWD
  if [ -n "$HOME" ] && [ "$HOME" != / ]; then
    case $p in
      "$HOME") p='~' ;;
      "$HOME"/*) p="~${p#"$HOME"}" ;;
    esac
  fi
  local IFS=/ parts
  set -f
  parts=($p)
  set +f
  local lead=''
  if [ "${parts[0]}" = '' ]; then
    lead=/
    parts=("${parts[@]:1}")
  fi
  local n=${#parts[@]}
  if [ "$n" -ge 5 ]; then
    p="$lead${parts[0]}/…/${parts[n-3]}/${parts[n-2]}/${parts[n-1]}"
  fi
  printf '%s' "$p"
}

__evs_git_branch() {
  local d=$PWD
  while :; do
    if [ -e "$d/.git" ]; then
      command git symbolic-ref --quiet --short HEAD 2>/dev/null ||
        command git rev-parse --short HEAD 2>/dev/null
      return
    fi
    if [ "$d" = / ] || [ -z "$d" ]; then return; fi
    d=${d%/*}
    [ -n "$d" ] || d=/
  done
}

# Every escape sits inside \001..\002 (what \[ \] become) so readline knows
# the prompt's printed width and redraws, wraps and erases correctly. The
# dynamic parts are plain variables: PS1 expands them once, so a directory
# or branch name cannot inject escapes or commands.
__evs_prompt() {
  local rc=$?
  local b
  b=$(__evs_git_branch)
  __evs_ps_dir=$(__evs_dir)
  if [ -n "$b" ]; then
    __evs_ps_branch=" "$'\001\e[90m\002'"$b"$'\001\e[39m\002'
  else
    __evs_ps_branch=
  fi
  if [ "$rc" -eq 0 ]; then
    __evs_ps_mark=$'\001\e[35m\002'"$__evs_marker"$'\001\e[39m\002'
  else
    __evs_ps_mark=$'\001\e[31m\002'"$__evs_marker"$'\001\e[39m\002'
  fi
  return $rc
}

case "${PROMPT_COMMAND:-}" in
  *__evs_prompt*) ;;
  *) PROMPT_COMMAND="__evs_prompt${PROMPT_COMMAND:+;$PROMPT_COMMAND}" ;;
esac

PS1='\[\e[1m\]${__evs_ps_dir}\[\e[22m\]${__evs_ps_branch} ${__evs_ps_mark} '
