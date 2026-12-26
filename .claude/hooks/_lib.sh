#!/bin/sh
# Sourced by every hook in this directory; never registered as one itself.
#
# What lives here is the part that must not drift: the reading of the payload and the walker that decides where one
# command ends and the next begins. One definition, so that the hooks never disagree about what they are looking at.
# A hook sources it and calls hook_read_command (Bash payloads) or hook_read_file_path (Edit, MultiEdit and Write
# payloads), then ends with hook_notify or hook_deny. Without jq a hook cannot read its payload, so its guard is off: it
# says so on stderr and exits 1, which Claude Code shows as a hook error and which lets the call go ahead. It never
# blocks a tool call over a missing tool, and it is never off unnoticed (jq comes from .mise.toml).
command -v jq >/dev/null 2>&1 || {
	echo "jq is missing, so the ToneSmith hook $(basename -- "$0") is off: install it with mise install (CONTRIBUTING.md)" >&2
	exit 1
}

# An operator inside quotes is text, not a command boundary: a commit message that quotes a trigger must not read as an
# invocation of it. Walk the command tracking the quote state and cut only on an unquoted ; & | or newline. A
# backslash-newline joins lines. The quotes stay in the segment, for the next stage.
split='{ s = s sep $0; sep = "\n" }
END {
	for (i = 1; i <= length(s); i++) {
		c = substr(s, i, 1)
		if (q != "\047" && c == "\\") {
			c = substr(s, ++i, 1)
			if (c == "\n") continue
			seg = seg "\\"
		}
		else if (q == "") {
			if (c == "\042" || c == "\047") q = c
			else if (index(";&|\n", c)) { print seg; seg = ""; continue }
		}
		else if (c == q) q = ""
		if (c == "\n") c = " "
		seg = seg c
	}
	print seg
}'

# Quoting and escaping are how a word is spelled, not what it says: \git, "git" and git "stash" all reach git and
# stash. Drop an unescaped " or ' and a backslash outside single quotes, and keep the character it protected.
unquote='{
	out = ""; q = ""
	for (i = 1; i <= length($0); i++) {
		c = substr($0, i, 1)
		if (q != "\047" && c == "\\") { c = substr($0, ++i, 1); if (c == "") continue }
		else if (q == "") { if (c == "\042" || c == "\047") { q = c; continue } }
		else if (c == q) { q = ""; continue }
		out = out c
	}
	print out
}'

# Strip what stands between the start of a segment and the command name: a subshell or group opener, the shell
# keywords that run the next word as a command (`then git stash`), VAR=value prefixes, wrappers that hand the rest to
# another command (env, sudo, timeout, nohup, nice, xargs...) with their options and the duration of `timeout`, and the
# path the binary was reached through. Then drop the closer a subshell leaves on its last segment. The prefixes are one
# repeated alternation, because `timeout 9 env FOO=1 git stash` interleaves three kinds and a sed `s` fires once.
# A wrapper option in -[nksuCIPLd] takes the next word as its value; any other option stands alone.
norm='s/^[[:space:]]+//; s#^([({][[:space:]]*|((!|if|then|do|else|elif|while|until|eval)|[A-Za-z_][A-Za-z0-9_]*=[^[:space:]]*|([^[:space:]]*/)?(sudo|env|command|exec|nice|timeout|time|nohup|xargs)([[:space:]]+(-[nksuCIPLd][[:space:]]+[^[:space:]]+|-[^[:space:]]+|[0-9][0-9.]*[smhd]?))*)[[:space:]]+)*##; s#[[:space:]]*[)}]+[[:space:]]*$##; s#^([^[:space:]]*/)([^[:space:]]+)#\2#'

# `git -C dir stash` and `git --no-pager stash` run the subcommand after the options of git itself: drop those options
# (-C and -c with their value, --git-dir, --work-tree, --namespace and --exec-path with a separate value, any other
# option alone) so that a segment starting with `git` is followed by its subcommand.
gitopts='s#^git([[:space:]]+(-[Cc][[:space:]]+[^[:space:]]+|--(git-dir|work-tree|namespace|exec-path)[[:space:]]+[^[:space:]]+|-[-A-Za-z][^[:space:]]*))+([[:space:]]+|$)#git #'

# Set cmd from the Bash payload on stdin, or leave the hook silently when it carries no command. Called plain, not in a
# substitution: the exit has to reach the hook, not a subshell.
hook_read_command() {
	cmd=$(jq -r '.tool_input.command // empty' 2>/dev/null)
	[ -n "$cmd" ] || exit 0
}

# The same for an Edit, MultiEdit or Write payload, which names a file instead of a command.
hook_read_file_path() {
	path=$(jq -r '.tool_input.file_path // empty' 2>/dev/null)
	[ -n "$path" ] || exit 0
}

# One line per simple command of cmd, spelled bare: the words the shell will run, in the spellings above.
# Limits: the hooks catch slips, not someone set on getting past them. These get past unseen: a command substitution
# (`echo $(git stash)`), a command handed to a shell (`sh -c "git stash"`, `bash -c ...`), an assignment whose quoted
# value holds a space (`FOO="a b" git stash`), a git alias (`git -c alias.s=stash s`), and a quoted git directory with a
# space (`git -C "my dir" stash`). The other way round, a line of a heredoc body is read as a command, and so is
# `git stash --help`: both are refused, which costs a rewording.
hook_segments() {
	printf '%s\n' "$cmd" | awk "$split" | awk "$unquote" | sed -E "$norm" | sed -E "$gitopts"
}

# Add context for Claude and let the call go ahead.
hook_notify() {
	jq -nc --arg m "$1" '{hookSpecificOutput:{hookEventName:"PreToolUse",additionalContext:$m}}'
	exit 0
}

# Refuse the call; the reason reaches Claude in place of the result. A denial holds in every permission mode.
hook_deny() {
	jq -nc --arg r "$1" \
		'{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$r}}'
	exit 0
}
