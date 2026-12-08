#!/usr/bin/env bash
# Drive a disposable, fully isolated a-stack service for verification.
# Usage: see ../SKILL.md. Every subcommand except `up` needs VERIFY_RUN.
# shellcheck disable=SC2153 # run.env sets the caps vars.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(git -C "$here" rev-parse --show-toplevel)"

die() {
	echo "control.sh: $*" >&2
	exit 1
}

check_storage_parent() {
	local path="$1" protected resolved
	for protected in "$HOME/.local/state/a-stack" "$HOME/.local/state/a-stack-agents" \
		"$HOME/.cache/a-stack" "$HOME/.claude" "$HOME/.codex" \
		"${XDG_STATE_HOME:-$HOME/.local/state}/a-stack" "${XDG_CACHE_HOME:-$HOME/.cache}/a-stack" \
		"${CLAUDE_CONFIG_DIR:-$HOME/.claude}" "${CODEX_HOME:-$HOME/.codex}"; do
		[[ $path/ != "${protected%/}/"* ]] || die "path is inside user data: $path"
		resolved="$(realpath -m -- "$protected")"
		[[ $path/ != "$resolved/"* ]] || die "path is inside user data: $path"
	done
}

check_run_dir() {
	check_storage_parent "${VERIFY_RUN:-}"
	[[ ${VERIFY_RUN:-} == /*/verify-a-stack.* && $(basename "$VERIFY_RUN") == verify-a-stack.* &&
		-d $VERIFY_RUN && ! -L $VERIFY_RUN && -O $VERIFY_RUN &&
		$(stat -c %a "$VERIFY_RUN") == 700 ]] || die "VERIFY_RUN must name a private run directory"
}

need_run() {
	[[ -n ${VERIFY_RUN:-} && -f ${VERIFY_RUN:-}/run.env ]] || die "VERIFY_RUN is not set. Follow Launch in SKILL.md."
	check_run_dir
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

# Keep service selection and commands with host effects in the helper.
check_command() {
	local arg path flag project=0 no_browser=0
	case "${1:-} ${2:-}" in
	"workspace create" | "workspace list" | "session create" | "session list" | "session inspect" | "session appoint" | \
	"agent register" | "agent list" | "hook install" | "hook enroll" | "hook status" | \
	task\ * | mail\ * | answer\ * | mcp\ * | open\ * | health\ * | version\ *) ;;
	*) die "run: unsupported command ${1:-} ${2:-}" ;;
	esac
	local needs_path=""
	for arg in "$@"; do
		if [[ -n $needs_path ]]; then
			path=$arg
			flag=$needs_path
			needs_path=""
		else
			[[ $arg == -* ]] || continue
			flag=$arg
			while [[ $flag == -* ]]; do flag=${flag#-}; done
			case "${flag%%=*}" in
			"") die "run: unexpected option separator" ;;
			state-dir | remote | share | relay | herdr-executable)
				die "run: $arg can select resources outside this run" ;;
			project)
				if [[ $arg == --project ]]; then project=1; fi
				continue ;;
			no-browser)
				if [[ $arg == --no-browser ]]; then no_browser=1; fi
				continue ;;
			credential-file | new-credential-file | cursor-file | body-file | path | output | runtime-file)
				if [[ $flag != *=* ]]; then
					needs_path=$flag
					continue
				fi
				path=${flag#*=}
				flag=${flag%%=*}
				;;
			*) continue ;;
			esac
		fi
		[[ $flag == cursor-file && $path == - ]] && continue
		[[ $path == /* && $(realpath -m -- "$path") == "$VERIFY_RUN/"* ]] || die "run: --$flag requires an absolute path inside VERIFY_RUN"
	done
	[[ -z $needs_path ]] || die "run: --$needs_path requires a path"
	if [[ $1 == open && $no_browser == 0 ]]; then die "run: open requires --no-browser"; fi
	if [[ $1 == hook && $2 == install && $project == 0 ]]; then die "run: hook install requires --project"; fi
}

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
	[[ -z $as || $as == orch || $as == worker ]] || die "run: unknown Agent $as"
	[[ $stdin == /dev/null || $(realpath -m -- "$stdin") == "$VERIFY_RUN/"* ]] || die "run: stdin must be inside VERIFY_RUN"
	check_command "$@"
	local args=("$@" --state-dir "$STATE" --json)
	[[ -n $as ]] && args+=(--as agent --credential-file "$(cred "$as")")
	record "$label" "$stdin" "$expect" "$BIN" "${args[@]}"
}

# record LABEL STDIN EXPECT_FAIL ARGV... : run in the isolated env, keep cmd/stdin/stdout/stderr/exit.
record() {
	local label="$1" stdin="$2" expect="$3"
	shift 3
	[[ $label =~ ^[[:alnum:]_-]+$ ]] || die "invalid step label: $label"
	same_service || die "service discovery changed; run doctor"
	local n
	n=$(($(cat "$VERIFY_RUN/step") + 1))
	echo "$n" >"$VERIFY_RUN/step"
	local base
	base="$EVIDENCE/steps/$(printf %02d "$n")-$label"
	local arg
	for arg in "$@"; do
		printf '%q ' "${arg//"$VERIFY_RUN"/\$VERIFY_RUN}"
	done >"$base.cmd"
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

serve_process() {
	python3 - "$1" "$VERIFY_RUN" "${@:2}" <<'PY'
import os
from pathlib import Path
import select
import signal
import sys

action, run, *launch_identity = sys.argv[1:]
run = Path(run)
try:
    if action == "rollback":
        pid, started = launch_identity
    else:
        pid = (run / "serve.pid").read_text()
        started = (run / "serve.start").read_text()
    pid = int(pid)
except (FileNotFoundError, ValueError):
    sys.exit(1)

try:
    with os.fdopen(os.pidfd_open(pid)) as fd:
        proc = Path("/proc") / str(pid)
        if (proc / "stat").read_text().rsplit(")", 1)[1].split()[19] != started:
            sys.exit(1)
        if action != "rollback":
            binary = run / "bin/a-stack"
            expected = [os.fsencode(arg) for arg in
                        (binary, "serve", "--state-dir", run / "state",
                         "--listen", "127.0.0.1:0", "--json")]
            if os.readlink(proc / "exe") != str(binary):
                sys.exit(1)
            if (proc / "cmdline").read_bytes().split(b"\0") != expected + [b""]:
                sys.exit(1)
        if action != "check":
            poll = select.poll()
            poll.register(fd, select.POLLIN)
            signal.pidfd_send_signal(fd.fileno(), signal.SIGTERM)
            if not poll.poll(10_000):
                signal.pidfd_send_signal(fd.fileno(), signal.SIGKILL)
                if not poll.poll(2_000):
                    sys.exit(2)
except (FileNotFoundError, ProcessLookupError):
    sys.exit(1 if action == "check" else 0)
PY
}

service_url() {
	jq -er '.url | select(type == "string" and test("^http://127[.]0[.]0[.]1:[0-9]+$"))' "$STATE/service.json"
}

same_service() {
	service_url >/dev/null && cmp -s "$STATE/service.json" "$VERIFY_RUN/service.json"
}

rollback_launch() {
	if [[ -n ${launch_pid:-} ]]; then
		serve_process rollback "$launch_pid" "${launch_started:-}" ||
			die "could not confirm exit of the verification service in $VERIFY_RUN"
	fi
	rm -rf -- "$VERIFY_RUN"
}

cmd_up() {
	[[ -z ${VERIFY_RUN:-} ]] || die "VERIFY_RUN is already set ($VERIFY_RUN); run down first or unset it"
	local id run parent evidence
	id="$(date +%Y%m%d-%H%M%S)-$$"
	umask 077
	python3 -c 'import os; os.close(os.pidfd_open(os.getpid()))'
	parent="${TMPDIR:-/tmp}"
	evidence="${VERIFY_EVIDENCE_ROOT:-$HOME/.local/state/verify-a-stack}"
	check_storage_parent "$parent"
	check_storage_parent "$evidence"
	parent="$(realpath -- "$parent")"
	evidence="$(realpath -m -- "$evidence")/$id"
	check_storage_parent "$parent"
	check_storage_parent "$evidence"
	run="$(mktemp -d "$parent/verify-a-stack.XXXXXX")"
	VERIFY_RUN="$run"
	trap rollback_launch EXIT
	trap 'exit 130' INT
	trap 'exit 143' TERM
	mkdir -p "$evidence/steps" "$run"/{bin,state,credentials,tmp,home,project} "$run"/xdg/{state,config,data,cache}
	echo 0 >"$run/step"
	echo "building a-stack from $repo (evidence: $evidence)" >&2
	git -C "$repo" rev-parse HEAD >"$evidence/revision"
	git -C "$repo" status --porcelain --untracked-files=normal >"$evidence/build-status"
	(cd "$repo" && CGO_ENABLED=1 GOTOOLCHAIN="${GOTOOLCHAIN:-local}" go build -o "$run/bin/a-stack" ./cmd/a-stack) >&2
	printf 'BIN=%q\nSTATE=%q\nPROJECT=%q\nEVIDENCE=%q\n' \
		"$run/bin/a-stack" "$run/state" "$run/project" "$evidence" >"$run/run.env"
	need_run
	# Port 0: never collide with the user's service; setsid: own process group.
	iso true
	local interrupted=0 pid stat
	local -a fields
	# Record the direct child before handling an interrupt.
	trap 'interrupted=130' INT
	trap 'interrupted=143' TERM
	(cd "$PROJECT" && exec env -i "${ISO_ENV[@]}" setsid "$BIN" serve --state-dir "$STATE" --listen 127.0.0.1:0 --json) \
		>"$evidence/serve.stdout" 2>"$evidence/serve.stderr" </dev/null &
	pid=$!
	launch_pid="$pid"
	if ! read -r stat 2>/dev/null <"/proc/$pid/stat"; then
		cat "$evidence/serve.stderr" >&2
		die "could not record the verification service"
	fi
	# The command name in stat can contain spaces or parentheses.
	read -ra fields <<<"${stat##*) }"
	launch_started="${fields[19]}"
	printf '%s' "$launch_started" >"$run/serve.start"
	printf '%s\n' "$pid" >"$run/serve.pid"
	trap 'exit 130' INT
	trap 'exit 143' TERM
	if ((interrupted)); then exit "$interrupted"; fi
	for _ in $(seq 100); do
		if service_url >/dev/null 2>&1 && iso "$BIN" health --state-dir "$STATE" --json >"$evidence/health.json" 2>/dev/null; then
			cp "$STATE/service.json" "$VERIFY_RUN/service.json"
			printf 'export VERIFY_RUN=%q\n' "$run"
			echo "a-stack up: run=$run evidence=$evidence pid=$(cat "$run/serve.pid")" >&2
			trap - EXIT INT TERM
			return 0
		fi
		kill -0 "$(cat "$run/serve.pid")" 2>/dev/null || break
		sleep 0.1
	done
	cat "$evidence/serve.stderr" >&2
	die "service did not become healthy"
}

cmd_doctor() {
	need_run
	local pid ok=1
	pid="$(cat "$VERIFY_RUN/serve.pid" 2>/dev/null || echo)"
	check() {
		local label="$1"
		shift
		if "$@"; then echo "ok   $label"; else echo "FAIL $label"; ok=0; fi
	}
	check_value() {
		if [[ -z $2 ]]; then check "$1" false; else check "$1" test "$2" = "$3"; fi
	}
	check "run dir is private" check_run_dir
	check "state dir is not the user default" test "$STATE" != "$HOME/.local/state/a-stack"
	check "serve pid $pid is ours" serve_process check
	check "service url matches the original loopback endpoint" same_service
	[[ $ok == 1 ]] || return 1
	if ! iso "$BIN" health --state-dir "$STATE" --json >"$VERIFY_RUN/doctor.json"; then
		echo "FAIL health did not answer on our state dir"
		return 1
	fi
	echo "ok   health answers on our state dir"
	check_value "service runs this build" \
		"$(jq -r '.data.version | strings' "$VERIFY_RUN/doctor.json")" \
		"$(iso "$BIN" version --json | jq -r '.data.version | strings')"
	check_value "same database as at startup" \
		"$(jq -r '.data.database_id | strings' "$VERIFY_RUN/doctor.json")" \
		"$(jq -r '.data.database_id | strings' "$EVIDENCE/health.json")"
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
	serve_process stop || die "could not confirm exit of the verification service"
	rm -rf -- "$VERIFY_RUN"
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
