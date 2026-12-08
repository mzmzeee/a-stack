#!/usr/bin/env bash
# Drive a disposable, fully isolated a-stack service for verification.
# Usage: see ../SKILL.md. Every subcommand except `up` needs VERIFY_RUN.
# shellcheck disable=SC2016,SC2153 # check() evals its quoted test; run.env sets the caps vars.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(git -C "$here" rev-parse --show-toplevel)"

die() {
	echo "control.sh: $*" >&2
	exit 1
}

need_run() {
	[[ -n ${VERIFY_RUN:-} && -f ${VERIFY_RUN:-}/run.env ]] || die "VERIFY_RUN is not set to a live run dir; run: eval \"\$($0 up)\""
	# shellcheck disable=SC1091
	source "$VERIFY_RUN/run.env"
}

# The binary only ever sees throwaway HOME/XDG/harness dirs: never the user's
# ~/.local/state/a-stack, ~/.claude/settings.json, ~/.codex or hook cache.
iso() {
	local r="$VERIFY_RUN"
	ISO_ENV=(PATH="/usr/local/bin:/usr/bin:/bin" LANG=C.UTF-8
		HOME="$r/home" XDG_STATE_HOME="$r/xdg/state" XDG_CONFIG_HOME="$r/xdg/config"
		XDG_DATA_HOME="$r/xdg/data" XDG_CACHE_HOME="$r/xdg/cache"
		CLAUDE_CONFIG_DIR="$r/home/.claude" CODEX_HOME="$r/home/.codex"
		PI_CODING_AGENT_DIR="$r/home/.pi/agent" OPENCODE_CONFIG_DIR="$r/xdg/config/opencode"
		TMPDIR="$r/tmp")
	env -i "${ISO_ENV[@]}" "$@"
}

cred() { echo "$VERIFY_RUN/credentials/$1.json"; }

# run LABEL [--as NAME] [--stdin FILE] [--expect-fail] -- ARGS...
# Runs `a-stack ARGS --state-dir S --json` in PROJECT and records the step.
cmd_run() {
	need_run
	local label="$1" as="" stdin=/dev/null expect=0
	shift
	while [[ $# -gt 0 && $1 != -- ]]; do
		case "$1" in
		--as) as="$2" && shift 2 ;;
		--stdin) stdin="$2" && shift 2 ;;
		--expect-fail) expect=1 && shift ;;
		*) die "run: unknown option $1" ;;
		esac
	done
	[[ ${1:-} == -- ]] || die "run LABEL [--as NAME] [--stdin FILE] [--expect-fail] -- ARGS..."
	shift
	local args=("$@" --state-dir "$STATE" --json)
	[[ -n $as ]] && args+=(--as agent --credential-file "$(cred "$as")")
	record "$label" "$stdin" "$expect" "$BIN" "${args[@]}"
}

# record LABEL STDIN EXPECT_FAIL ARGV... : run in the isolated env, keep cmd/stdin/stdout/stderr/exit.
record() {
	local label="$1" stdin="$2" expect="$3"
	shift 3
	local n
	n=$(($(cat "$VERIFY_RUN/step") + 1))
	echo "$n" >"$VERIFY_RUN/step"
	local base
	base="$EVIDENCE/steps/$(printf %02d "$n")-$label"
	printf '%q ' "$@" | sed "s#$VERIFY_RUN#\$VERIFY_RUN#g" >"$base.cmd"
	echo >>"$base.cmd"
	[[ $stdin != /dev/null ]] && cp "$stdin" "$base.stdin"
	local code=0
	(cd "$PROJECT" && iso "$@") <"$stdin" >"$base.stdout" 2>"$base.stderr" || code=$?
	echo "$code" >"$base.exit"
	cat "$base.stdout"
	cat "$base.stderr" >&2
	if [[ $expect == 1 ]]; then
		[[ $code != 0 ]] || die "step $label succeeded but --expect-fail was given"
		return 0
	fi
	[[ $code == 0 ]] || die "step $label exited $code (see $base.stderr)"
}

cmd_up() {
	[[ -z ${VERIFY_RUN:-} ]] || die "VERIFY_RUN is already set ($VERIFY_RUN); run down first or unset it"
	local id run
	id="$(date +%Y%m%d-%H%M%S)-$$"
	umask 077
	run="$(mktemp -d "${TMPDIR:-/tmp}/verify-a-stack.XXXXXX")"
	local evidence="${VERIFY_EVIDENCE_ROOT:-$HOME/.local/state/verify-a-stack}/$id"
	mkdir -p "$evidence/steps" "$run"/{bin,state,credentials,tmp,home,project} "$run"/xdg/{state,config,data,cache}
	echo 0 >"$run/step"
	echo "building a-stack from $repo" >&2
	(cd "$repo" && CGO_ENABLED=1 GOTOOLCHAIN="${GOTOOLCHAIN:-local}" go build -o "$run/bin/a-stack" ./cmd/a-stack) >&2
	git -C "$repo" rev-parse HEAD >"$evidence/revision"
	cat >"$run/run.env" <<EOF
BIN=$run/bin/a-stack
STATE=$run/state
PROJECT=$run/project
EVIDENCE=$evidence
EOF
	VERIFY_RUN="$run"
	need_run
	# Port 0: never collide with the user's service; setsid: own process group.
	iso true
	(cd "$PROJECT" && exec env -i "${ISO_ENV[@]}" setsid "$BIN" serve --state-dir "$STATE" --listen 127.0.0.1:0 --json) \
		>"$evidence/serve.stdout" 2>"$evidence/serve.stderr" </dev/null &
	echo $! >"$run/serve.pid"
	for _ in $(seq 100); do
		if iso "$BIN" health --state-dir "$STATE" --json >"$evidence/health.json" 2>/dev/null; then
			echo "export VERIFY_RUN=$run"
			echo "a-stack up: run=$run evidence=$evidence pid=$(cat "$run/serve.pid")" >&2
			return 0
		fi
		kill -0 "$(cat "$run/serve.pid")" 2>/dev/null || break
		sleep 0.1
	done
	cat "$evidence/serve.stderr" >&2
	die "service did not become healthy; run: VERIFY_RUN=$run $0 down"
}

cmd_doctor() {
	need_run
	local pid ok=1
	pid="$(cat "$VERIFY_RUN/serve.pid" 2>/dev/null || echo)"
	check() { if eval "$2"; then echo "ok   $1"; else echo "FAIL $1"; ok=0; fi; }
	check "run dir is private" '[[ $(stat -c %a "$VERIFY_RUN") == 700 ]]'
	check "state dir is not the user default" '[[ $STATE != "$HOME/.local/state/a-stack" ]]'
	check "serve pid $pid is ours" '[[ -n $pid ]] && ps -o args= -p "$pid" | grep -qF -- "$BIN serve --state-dir $STATE"'
	check "health answers on our state dir" 'iso "$BIN" health --state-dir "$STATE" --json >"$VERIFY_RUN/doctor.json" 2>/dev/null'
	check "service runs this build" '[[ $(jq -r .data.version "$VERIFY_RUN/doctor.json") == $(iso "$BIN" version --json | jq -r .data.version) ]]'
	check "same database as at startup" '[[ $(jq -r .data.database_id "$VERIFY_RUN/doctor.json") == $(jq -r .data.database_id "$EVIDENCE/health.json") ]]'
	check "service url is loopback" 'jq -r .url "$STATE/service.json" | grep -q "^http://127.0.0.1:"'
	echo "url=$(jq -r .url "$STATE/service.json" 2>/dev/null) version=$(jq -r .data.version "$VERIFY_RUN/doctor.json" 2>/dev/null) evidence=$EVIDENCE"
	[[ $ok == 1 ]]
}

# seed: Workspace on PROJECT, Session "Verify", 01-orchestrator (appointed) and 02-worker.
cmd_seed() {
	need_run
	local ws ses orch worker
	ws=$(cmd_run seed-workspace -- workspace create --path "$PROJECT" --operation-id verify-workspace | jq -r .data.resource_id)
	ses=$(cmd_run seed-session -- session create --workspace "$ws" --name Verify --operation-id verify-session | jq -r .data.resource_id)
	orch=$(cmd_run seed-orchestrator -- agent register --workspace "$ws" --session "$ses" --name 01-orchestrator \
		--new-credential-file "$(cred orch)" --operation-id verify-register-orch | jq -r .data.resource_id)
	worker=$(cmd_run seed-worker -- agent register --workspace "$ws" --session "$ses" --name 02-worker \
		--new-credential-file "$(cred worker)" --operation-id verify-register-worker | jq -r .data.resource_id)
	cmd_run seed-appoint -- session appoint --workspace "$ws" --session "$ses" --agent "$orch" \
		--expected-revision 1 --operation-id verify-appoint >/dev/null
	printf 'WS=%s\nSESSION=%s\nORCH_ID=%s\nWORKER_ID=%s\n' "$ws" "$ses" "$orch" "$worker" | tee -a "$VERIFY_RUN/run.env"
}

# hook LABEL EVENT NATIVE_SESSION: run the Claude Code hook command that
# `hook install --project --claude` wrote, the way Claude Code does: via sh, event JSON on stdin.
cmd_hook() {
	need_run
	local label="$1" event="$2" native="$3" settings="$PROJECT/.claude/settings.local.json" command
	command=$(jq -r --arg e "$event" '.hooks[$e][]?.hooks[]?.command' "$settings" | grep -F -- "$BIN" | head -1)
	[[ -n $command ]] || die "no a-stack $event hook in $settings; run hook install --project --claude first"
	jq -nc --arg e "$event" --arg c "$PROJECT" --arg s "$native" \
		'{hook_event_name:$e, cwd:$c, session_id:$s, tool_name:"Bash", tool_input:{command:"true"}}' >"$VERIFY_RUN/tmp/event.json"
	record "$label" "$VERIFY_RUN/tmp/event.json" 0 sh -c "$command"
}

cmd_down() {
	need_run
	local pid
	pid="$(cat "$VERIFY_RUN/serve.pid" 2>/dev/null || echo)"
	if [[ -n $pid ]] && ps -o args= -p "$pid" | grep -qF -- "$BIN serve --state-dir $STATE"; then
		kill -TERM "$pid"
		for _ in $(seq 100); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
		kill -0 "$pid" 2>/dev/null && kill -KILL "$pid"
	fi
	[[ $(basename "$VERIFY_RUN") == verify-a-stack.* ]] || die "refusing to delete unexpected run dir $VERIFY_RUN"
	rm -rf "$VERIFY_RUN"
	[[ -d $EVIDENCE ]] && echo "a-stack down: evidence kept at $EVIDENCE" >&2
	echo "unset VERIFY_RUN"
}

sub="${1:-}"
shift || true
case "$sub" in
up | doctor | seed | down) "cmd_$sub" "$@" ;;
run | hook) "cmd_$sub" "$@" ;;
env) need_run && cat "$VERIFY_RUN/run.env" ;;
*) die "usage: control.sh up|doctor|seed|run|hook|env|down (see SKILL.md)" ;;
esac
