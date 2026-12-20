#!/usr/bin/env bash
# Fails when a chat composer control leaves the viewport at a phone width, with
# the run working (Stop shown) and idle. jsdom does no layout, so this is the
# guard against a new composer button pushing Send off screen.
#
#   composer-fit.sh S        start the voice-check fixture in S (an empty
#                            mktemp -d, mode 700), measure, stop it
#   composer-fit.sh S PORT   measure a fixture houston already running on PORT
#
# Needs agent-browser with its own session (AGENT_BROWSER_SESSION). Screenshots
# land in $S/shots. Prints one line per width and state with Send's box.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
[ $# -ge 1 ] && [ $# -le 2 ] || {
	echo "usage: $0 S [PORT]" >&2
	exit 2
}
S=$1
port=${2:-}
[ -n "${AGENT_BROWSER_SESSION:-}" ] || {
	echo "set AGENT_BROWSER_SESSION to a private session name" >&2
	exit 2
}

started=
cleanup() {
	agent-browser close >/dev/null 2>&1 || true
	[ -z "$started" ] || "$here/voice-check.sh" "$S" stop || true
}
trap cleanup EXIT INT TERM

if [ -z "$port" ]; then
	started=1
	port=$("$here/voice-check.sh" "$S" | sed -n 's/^PORT=//p')
fi
mkdir -p -- "$S/shots"

# Widths are CSS px of the layout viewport. Every control in .composer-actions
# must sit inside it, and Send must keep the 44px tap size.
measure='(() => {
  const vw = document.documentElement.clientWidth
  const bar = document.querySelector(".chat-composer .composer-actions")
  if (!bar) return JSON.stringify({ error: "no composer row" })
  const send = bar.querySelector("button[aria-label=Send]")
  if (!send) return JSON.stringify({ error: "no Send button" })
  const out = []
  for (const el of bar.querySelectorAll("button")) {
    const r = el.getBoundingClientRect()
    if (r.width === 0) continue
    if (r.left < 0 || r.right > vw + 0.5) out.push((el.getAttribute("aria-label") || el.textContent.trim()) + " " + Math.round(r.left) + ".." + Math.round(r.right))
  }
  const s = send.getBoundingClientRect()
  return JSON.stringify({ vw, stop: !!bar.querySelector("[aria-label=\"Stop agent\"]"), send: [Math.round(s.left), Math.round(s.right), Math.round(s.width), Math.round(s.height)], outside: out })
})()'

# Registered once, before the first navigation; both stack on every later load.
agent-browser open --init-script "$here/voice-init.js,$here/composer-init.js" >/dev/null

fail=0
for state in running idle; do
	for w in 320 360 390; do
		agent-browser set viewport "$w" 780 >/dev/null
		# Load twice: the init scripts read the state at load, and storage
		# is only writable once an origin is open.
		agent-browser open "http://127.0.0.1:$port/" >/dev/null
		agent-browser eval "localStorage.setItem('composerFitState', '$state')" >/dev/null
		agent-browser open "http://127.0.0.1:$port/" >/dev/null
		agent-browser wait 1500 >/dev/null
		run=$(agent-browser eval "sessionStorage.getItem('voiceCheckSuperRunId')" | tr -d '"')
		[ -n "$run" ] && [ "$run" != null ] || {
			echo "no chat-capable fixture run found" >&2
			exit 1
		}
		agent-browser eval "location.hash = '#/fleet/$run/chat'" >/dev/null
		agent-browser wait 1500 >/dev/null
		# eval prints the returned string as JSON, so its quotes arrive escaped.
		res=$(agent-browser eval "$measure")
		res=${res//\\/}
		agent-browser screenshot "$S/shots/composer-$state-$w.png" >/dev/null
		echo "$state $w: $res"
		case $res in
		*'"outside":[]'*) ;;
		*) fail=1 ;;
		esac
		case $res in
		*'"error"'*) fail=1 ;;
		esac
		if [ "$state" = running ]; then
			case $res in *'"stop":true'*) ;; *) fail=1 ;; esac
		fi
		# Send width and height are the last two numbers of its box.
		box=$(printf '%s' "$res" | sed -n 's/.*"send":\[[0-9-]*,[0-9-]*,\([0-9]*\),\([0-9]*\)\].*/\1 \2/p')
		read -r bw bh <<<"$box"
		{ [ "${bw:-0}" -ge 44 ] && [ "${bh:-0}" -ge 44 ]; } || fail=1
	done
done
[ "$fail" = 0 ] || {
	echo "FAIL: a composer control is outside the viewport or Send is under 44px" >&2
	exit 1
}
echo "ok: Send and every composer control fit at 320, 360 and 390"
