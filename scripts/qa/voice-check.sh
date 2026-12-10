#!/usr/bin/env bash
# Starts or stops a scratch houston wired to a fake Gemini, for checking the
# voice features in a browser.
#
#   voice-check.sh S         build, write a fixture, start fakegemini and houston
#   voice-check.sh S stop    stop both
#
# S is an empty directory you made with mktemp -d (mode 700). Start marks it
# with .voicecheck; stop refuses a dir without that marker or with .houstonqa.
# Everything the processes write lives under it: houston's state in
# $S/fx/state, its HOME in $S/fx/home, a private empty tmux socket dir in
# $S/tmux (houston is started without $TMUX, so it can reach no tmux server)
# and an empty repo root in $S/repos. Houston listens on
# 127.0.0.1:<port from 17470-17499>, never 9090, and talks to fakegemini only.
# Removing S is left to the caller.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
# shellcheck source=/dev/null
. "$here/lib.sh"

usage() {
	echo "usage: $0 S [stop]" >&2
	exit 2
}

[ $# -ge 1 ] && [ $# -le 2 ] || usage
S=$1
action=${2:-start}
case $action in start | stop) ;; *) usage ;; esac

[[ $S == /* ]] || {
	echo "refusing: S must be an absolute path, got: $S" >&2
	exit 2
}
while [[ $S == */ && $S != / ]]; do S=${S%/}; done
[[ $S != / ]] || {
	echo "refusing: S must not be /" >&2
	exit 2
}
qa_check_dir
if [ "$action" = start ]; then
	if [ -n "$(ls -A -- "$S")" ]; then
		echo "refusing: $S must be empty" >&2
		exit 2
	fi
	: >"$S/.voicecheck"
elif [ ! -f "$S/.voicecheck" ] || [ -L "$S/.voicecheck" ]; then
	echo "refusing: $S has no .voicecheck marker, so this script did not start it" >&2
	exit 2
elif [ -e "$S/.houstonqa" ] || [ -L "$S/.houstonqa" ]; then
	echo "refusing: $S is a QA harness dir (.houstonqa), not a voice check dir" >&2
	exit 2
fi
qa_scrub_env

stop() {
	local port i
	qa_pidfile_kill "$S/houston.pid"
	qa_pidfile_kill "$S/fakegemini.pid"
	[ -f "$S/port" ] || return 0
	port=$(cat "$S/port")
	qa_check_port "$port"
	for ((i = 0; i < 100; i++)); do
		qa_port_in_use "$port" || return 0
		sleep 0.1
	done
	echo "port $port is still in use after stopping" >&2
	return 1
}

# record_pid PID FILE waits for the setsid child to exec the binary under S
# before trusting the pid, as houston.sh does.
record_pid() {
	local pid=$1 file=$2 i
	for ((i = 0; i < 50; i++)); do
		tr '\0' ' ' <"/proc/$pid/cmdline" 2>/dev/null | grep -qF -- "$S/" && break
		sleep 0.1
	done
	if [ "$i" = 50 ]; then
		echo "pid $pid is not a process of $S; stopping its group" >&2
		kill -TERM -- "-$pid" 2>/dev/null || true
		return 1
	fi
	echo "$pid" >"$file"
}

start() {
	local port fake pid i token body
	port=$(qa_pick_port)
	qa_check_port "$port"

	(umask 077 && mkdir -- "$S/tmux" "$S/repos")

	(cd "$root" && just ui-build)
	(cd "$root" && go build -o "$S/houston" .)
	(cd "$root" && go build -tags tools -o "$S/fakegemini" ./cmd/fakegemini)
	(cd "$root" && go run -tags tools ./cmd/loadfixture -dir "$S/fx" -sessions 40 -scale 0.05)

	setsid "$S/fakegemini" </dev/null >>"$S/fakegemini.log" 2>&1 &
	pid=$!
	record_pid "$pid" "$S/fakegemini.pid" || exit 1
	fake=
	for ((i = 0; i < 50; i++)); do
		fake=$(sed -n 's/^PORT=\([0-9]\{1,\}\)$/\1/p' "$S/fakegemini.log")
		[ -n "$fake" ] && break
		kill -0 "$pid" 2>/dev/null || break
		sleep 0.1
	done
	[ -n "$fake" ] || {
		echo "fakegemini did not report a port; log: $S/fakegemini.log" >&2
		stop || true
		exit 1
	}

	echo "$port" >"$S/port"
	HOME="$S/fx/home" \
		XDG_CONFIG_HOME="$S/fx/home/.config" \
		XDG_STATE_HOME="$S/fx/home/.local/state" \
		XDG_DATA_HOME="$S/fx/home/.local/share" \
		XDG_CACHE_HOME="$S/fx/home/.cache" \
		TMUX_TMPDIR="$S/tmux" \
		HOUSTON_GEMINI_KEY=fake-key \
		setsid "$S/houston" -status-dir "$S/fx/state" -repo-root "$S/repos" \
		-claude-mod=false -addr "127.0.0.1:$port" -mode tmux -no-opencode \
		-gemini-url "http://127.0.0.1:$fake/v1beta/interactions" -super-name Garage \
		</dev/null >>"$S/houston.log" 2>&1 &
	pid=$!
	record_pid "$pid" "$S/houston.pid" || {
		stop || true
		exit 1
	}

	# Houston truncates the token file before writing it, so an empty read
	# means it is not up yet. The header file is the only place the token is
	# copied to, and it is never printed.
	for ((i = 0; i < 100; i++)); do
		kill -0 "$pid" 2>/dev/null || {
			echo "houston exited during startup; tail of $S/houston.log:" >&2
			tail -n 5 "$S/houston.log" >&2
			stop || true
			exit 1
		}
		token=$(cat "$S/fx/state/token" 2>/dev/null || true)
		if [ -n "$token" ]; then
			(umask 077 && printf 'Authorization: Bearer %s\n' "$token" >"$S/auth.hdr")
			body=$(curl -fsS -H "@$S/auth.hdr" "http://127.0.0.1:$port/api/mode" 2>/dev/null || true)
			case $body in
			*'"mode":"tmux"'*)
				echo "PORT=$port"
				echo "S=$S"
				return 0
				;;
			esac
		fi
		sleep 0.1
	done
	echo "houston did not answer /api/mode within 10 s; tail of $S/houston.log:" >&2
	tail -n 5 "$S/houston.log" >&2
	stop || true
	exit 1
}

case $action in
start) start ;;
stop) stop ;;
esac
