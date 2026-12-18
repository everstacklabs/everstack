# Everstack interactive zsh setup.
#
# Installed as /etc/everstack/shell.zsh and sourced from /etc/zsh/zshrc, so
# it runs before ~/.zshrc. Put personal settings in ~/.zshrc; anything set
# there wins. The same prompt is defined for bash in shell.bash so a
# sandbox without zsh looks the same.

[[ -o interactive ]] || return 0

# A UTF-8 locale keeps line editing honest about the width of the prompt
# marker. Only applied when nothing is set at all.
[[ -n ${LC_ALL:-${LC_CTYPE:-$LANG}} ]] || export LANG=C.UTF-8

# Login shells advertise themselves as $SHELL, so tools that spawn "the
# user's shell" (editors, tmux, npm scripts) pick zsh too.
[[ -o login && -n ${commands[zsh]} ]] && export SHELL=${commands[zsh]}

# User-writable npm global prefix, so `npm i -g <tool>` needs no sudo and
# the tool is on PATH right away. Respects a prefix the runtime already set.
export NPM_CONFIG_PREFIX=${NPM_CONFIG_PREFIX:-$HOME/.npm-global}
[[ :$PATH: == *:$NPM_CONFIG_PREFIX/bin:* ]] || export PATH=$NPM_CONFIG_PREFIX/bin:$PATH

# History: shared across open shells, 10k entries, no duplicates.
HISTFILE=${HISTFILE:-$HOME/.zsh_history}
HISTSIZE=10000
SAVEHIST=10000
setopt SHARE_HISTORY HIST_IGNORE_DUPS HIST_IGNORE_ALL_DUPS HIST_IGNORE_SPACE \
  HIST_REDUCE_BLANKS HIST_VERIFY
setopt INTERACTIVE_COMMENTS AUTO_CD NO_BEEP

# Line editing: emacs keys, and up/down search history by what is already
# typed (an empty line steps through history as usual).
bindkey -e
autoload -Uz up-line-or-beginning-search down-line-or-beginning-search
zle -N up-line-or-beginning-search
zle -N down-line-or-beginning-search
for _evs_key in '^[[A' '^[OA' ${terminfo[kcuu1]}; do
  bindkey -- $_evs_key up-line-or-beginning-search
done
for _evs_key in '^[[B' '^[OB' ${terminfo[kcud1]}; do
  bindkey -- $_evs_key down-line-or-beginning-search
done
unset _evs_key

# Completion. -u skips the insecure-directory prompt (the sandbox user owns
# everything that matters). The dump lives in the cache dir, not in the
# working tree.
autoload -Uz compinit
_evs_cache=${XDG_CACHE_HOME:-$HOME/.cache}/zsh
[[ -d $_evs_cache ]] || mkdir -p -- $_evs_cache 2>/dev/null
compinit -u -d $_evs_cache/zcompdump-$ZSH_VERSION 2>/dev/null
unset _evs_cache
zstyle ':completion:*' menu select
zstyle ':completion:*' matcher-list 'm:{a-z}={A-Z}'
zstyle ':completion:*' list-colors ${(s.:.)LS_COLORS}

# Prompt: one line, no user@host. The directory in blue (home as ~), the
# git branch dimmed when inside a repo, then a green marker that turns red
# after a non-zero exit. A blank line separates each prompt from the
# previous command's output (not before the first one). Colours are ANSI
# palette indexes so the terminal theme decides the actual shade; zsh's
# %F/%f sequences are zero-width to the line editor, so redraws, wrapping
# and backspace never touch the prompt.
zmodload zsh/langinfo 2>/dev/null
if [[ ${langinfo[CODESET]} == UTF-8 ]]; then
  _evs_marker='❯'
else
  _evs_marker='>'
fi

# Walk up from $PWD looking for .git in-process, so directories outside a
# repo cost no fork; git itself runs only inside one. The branch goes into
# psvar and is shown with %v, never through prompt expansion, so a branch
# name cannot inject prompt escapes or commands.
_evs_prompt_precmd() {
  if [[ -n $_evs_prompted ]]; then
    print
  else
    _evs_prompted=1
  fi
  psvar[1]=
  local d=$PWD
  while true; do
    if [[ -e $d/.git ]]; then
      psvar[1]=$(command git symbolic-ref --quiet --short HEAD 2>/dev/null ||
        command git rev-parse --short HEAD 2>/dev/null)
      return
    fi
    [[ $d == / || -z $d ]] && return
    d=${d:h}
  done
}
autoload -Uz add-zsh-hook
add-zsh-hook precmd _evs_prompt_precmd

PROMPT="%F{4}%~%f%(1V. %F{8}%1v%f.) %(?.%F{2}.%F{1})${_evs_marker}%f "
RPROMPT=
unset _evs_marker

# Shell command audit, mirroring the bash hook in the Firecracker rootfs.
# Only active where that log exists and is writable.
if [[ -w /var/log/everstack/shell-audit.log ]]; then
  _evs_audit_preexec() {
    local cmd=$1
    [[ $cmd == ' '* || -z $cmd ]] && return
    cmd=${cmd//$'\t'/    }
    cmd=${cmd//$'\n'/\\n}
    print -r -- "$(date -u +%Y-%m-%dT%H:%M:%SZ)"$'\t'"${USER:-?}"$'\t'"$$"$'\t'"$cmd" \
      >> /var/log/everstack/shell-audit.log 2>/dev/null
  }
  add-zsh-hook preexec _evs_audit_preexec
fi

# Plugins from the distro packages. Suggestions are drawn in palette colour
# 8 (dim). Syntax highlighting has to load last.
ZSH_AUTOSUGGEST_HIGHLIGHT_STYLE='fg=8'
[[ -r /usr/share/zsh-autosuggestions/zsh-autosuggestions.zsh ]] &&
  source /usr/share/zsh-autosuggestions/zsh-autosuggestions.zsh
[[ -r /usr/share/zsh-syntax-highlighting/zsh-syntax-highlighting.zsh ]] &&
  source /usr/share/zsh-syntax-highlighting/zsh-syntax-highlighting.zsh
# Start the coding agent picked at sandbox create, once, on the first prompt
# of the first console shell (see /etc/everstack/coding-agent.sh).
if [[ -o interactive && -r /etc/everstack/coding-agent.sh && -r /run/everstack/coding-agent ]]; then
  emulate sh -c 'source /etc/everstack/coding-agent.sh'
  _evs_coding_agent_precmd() {
    add-zsh-hook -d precmd _evs_coding_agent_precmd
    _evs_launch_coding_agent
  }
  add-zsh-hook precmd _evs_coding_agent_precmd
fi
true
