#!/usr/bin/env bash
#  shellcheck disable=1090  ## 'Can't follow non-constant source.' The echo helpers come from cicd.bash at run time.
#  shellcheck disable=2016  ## 'Expressions don't expand in single quotes.' The bash -c bodies expand there.
#  shellcheck disable=2015  ## 'A && B || C is not if-then-else.' C is only the note on a failed check.
#  shellcheck disable=2329  ## 'This function is never invoked.' Each is called through fCheck.
#  shellcheck disable=2154  ## 'Referenced but not assigned.' __cpuJobs, __cpuBusy and __memCap come from include/cpu-limit.bash and include/mem-cap.bash.

##	Purpose:
##		Checks the step lines and the CPU rules: include/cpu-limit.bash's job
##		counts, load check and low priority, include/steps.bash's lines with
##		cicd.bash's own echo helpers, a quick host run of cicd.bash, once
##		passing and once with a step that fails, and include/mem-cap.bash's
##		memory cap on the container and on the run in a user scope.
##	Syntax:
##		steps-test.bash     ## about 2 minutes, most of it the quick run
##	Copyright © 2026 Jim Collier [ID: 2უNაɘ«҂թȹɤξπ๙¿ձϖ]
##	Licensed under The MIT License (MIT). Full text at:
##		https://mit-license.org/
##	SPDX-License-Identifier: MIT

set -uo pipefail

repoRoot="$(realpath -e "$(dirname "$0")/../..")"
inc="${repoRoot}/cicd/utility/include"
# shellcheck source=include/temp-run.bash
source "${inc}/temp-run.bash"
runDir="$(fTempDir_Make steps-test)"  ||  exit 1
export GITNIBLET_LOG_DIR="${runDir}/logs"  ## so the real runs below never pass for the newest run log
trap 'fSafeRm "${runDir}" > /dev/null' EXIT

declare -i fails=0
fCheck(){  ## id, name, then a command that passes or not. A subshell, so set -u stops only that check.
	local id="$1" name="$2"; shift 2
	if ( "$@" ); then echo "PASS ${id} ${name}"; else echo "FAIL ${id} ${name}"; fails+=1; fi
}

## cores | load | heavy | cap | jobs | busy
fPicks(){
	local row cores load heavy cap want wantBusy bad=0
	local -a f
	# shellcheck source=include/cpu-limit.bash
	source "${inc}/cpu-limit.bash"
	for row in \
		"32|10.00|||16|0"   "32|16.00|||16|0"  "32|16.01|||8|1"   "32|17|||8|1"  "32|3|||16|0" \
		"32|0.50|heavy||8|0" "32|40|heavy||8|1" "1|0.00|||1|0"    "2|5.00|||1|1" "32|1.00||3|3|0" \
		"32||||16|0"        "x|1|||1|0"        "32|${runDir}/x[\$(touch ${runDir}/pwned)]|||16|0"
	do
		IFS='|' read -r -a f <<< "${row}"
		cores="${f[0]}"; load="${f[1]}"; heavy="${f[2]:-}"; cap="${f[3]:-}"; want="${f[4]}"; wantBusy="${f[5]}"
		__cpuJobs=""; __cpuBusy=""
		fCpuLimit_Pick "${cores}" "${load}" "${heavy}" "${cap}"
		[[ "${__cpuJobs}" == "${want}" && "${__cpuBusy}" == "${wantBusy}" ]]  ||  { echo "  ${row} gave ${__cpuJobs} ${__cpuBusy}"; bad=1; }
	done
	[[ ! -e "${runDir}/pwned" ]]  ||  { echo "  a load string ran a command"; bad=1; }
	return "${bad}"
}
fCheck dedq2 "half the CPUs, a quarter when busy or heavy, capped, never under 1" fPicks

## On this box: the count matches the load right now, and the process drops to
## nice 19 and idle I/O.
fLive(){
	local out
	out="$(bash -c 'set -Eeuo pipefail; source "$1"; c="$(nproc)"
		echo "${GITNIBLET_JOBS} ${GOMAXPROCS} $(( GITNIBLET_BUSY ? c / 4 : c / 2 )) ${GITNIBLET_JOBS_MAX} $((c / 2))"
		fCpuLimit heavy; echo "${GITNIBLET_JOBS} $(( c / 4 > 0 ? c / 4 : 1 ))"
		ps -o ni= -p $$; ionice -p $$ 2> /dev/null || echo idle' _ "${inc}/cpu-limit.bash")"
	local -a l; mapfile -t l <<< "${out}"
	local -a a b; read -r -a a <<< "${l[0]}"; read -r -a b <<< "${l[1]}"
	[[ "${a[0]}" == "${a[1]}" && "${a[0]}" == "${a[2]}" && "${a[3]}" == "${a[4]}" && "${b[0]}" == "${b[1]}" && "${l[2]// /}" == "19" && "${l[3]}" == idle* ]]  ||  { echo "  ${out//$'\n'/ | }"; return 1; }
}
fCheck dedq3 "this box: GOMAXPROCS follows the count, heavy gets a quarter, nice 19 and idle I/O" fLive

## The step lines through cicd.bash's own echo helpers.
fWithEcho(){
	bash -c 'set -Eeuo pipefail; source <(sed -n "/^## Echo-related/,/^## Error-handling/p" "$1"); source "$2"; shift 2; eval "$*"' \
		_ "${repoRoot}/cicd/cicd.bash" "${inc}/steps.bash" "$@"
}
stampRe='[0-9]{8}-[0-9]{6}\.[0-9]{2}'
rule="$(printf '%.0s•' {1..79})"
fLines(){
	local out want
	out="$(fWithEcho 'fStep_Plan A; fStep_Plan B --b-off; fStep_Plan C; fSteps_Header "T" "extra"
		if fStep_Start A; then echo "out a"; fStep_End; fi
		if fStep_Start B; then echo "ran B"; fi
		if fStep_Start C; then echo "out c"; fStep_End; fi
		fStep_Fail; fSteps_Footer "T: done" "last"; fEcho_Clean')"
	want="$(printf '%s\n' "" "${rule}" "[ S: T; 2 steps, 1 off ]" "Off: B (--b-off)" "extra" "" "${rule}" \
		"[ S: Step 1 of 2; Starting A ]" "out a" "[ S: Step 1 of 2; PASS A ]" "" "${rule}" \
		"[ S: Step 2 of 2; Starting C ]" "out c" "[ S: Step 2 of 2; PASS C ]" "" "${rule}" "[ S: T: done ]" "last" "")"
	[[ "$(sed -E "s/${stampRe}/S/g" <<< "${out}")" == "${want}" ]]  ||  { diff <(sed -E "s/${stampRe}/S/g" <<< "${out}") <(echo "${want}") | sed 's/^/  /'; return 1; }
}
fCheck dedq4 "79-char rule, local time, Step N of M, off steps not counted, one blank between" fLines

fFailLine(){
	local out
	out="$(fWithEcho 'fStep_Plan A; fStep_Plan B; if fStep_Start B; then echo boom; fi; fStep_Fail; fStep_Fail')"
	[[ "$(grep -cE "^\[ ${stampRe}: Step 2 of 2; FAIL B \]$" <<< "${out}")" == 1 ]]  &&  ! grep -q PASS <<< "${out}"
}
fCheck dedq5 "an open step closes as FAIL, once" fFailLine

fNested(){
	local out
	out="$(fWithEcho 'fStep_Plan A; fStep_Plan B; fStep_Plan C; fSteps_Export; bash -c "$(declare -f fSteps_Import); fSteps_Import; echo \${#stepsOn[@]} \${stepsOn[2]}"')"
	[[ "${out}" == "3 C" ]]  ||  { echo "  got '${out}'"; return 1; }
}
fCheck dedq6 "a nested run takes the outer run's step list" fNested

## cicd.bash itself, on this host. Every step opens and closes in order, the
## count matches, and the run ends on a blank line.
flags=(-q --quick --no-sync --no-remote --no-container --no-install --no-hooks --no-publish --no-demo --no-format)
fRunShape(){  ## log, PASS|FAIL
	awk -v want="$2" '
		/^\[ [0-9]+-[0-9]+\.[0-9]+: .*; [0-9]+ steps/ { split($0, h, "; "); sub(/ steps.*/, "", h[2]); total = h[2] + 0; next }
		match($0, /Step [0-9]+ of [0-9]+; (Starting|PASS|FAIL) /) {
			split(substr($0, RSTART), w, /[ ;]+/); n = w[2] + 0; m = w[4] + 0; what = w[5]
			if (m != total) { print "  total " m " != " total; bad = 1 }
			if (what == "Starting") { if (n != last + 1 || open) { print "  out of order: " $0; bad = 1 } open = 1; last = n }
			else { if (!open || n != last) { print "  close without open: " $0; bad = 1 } open = 0; closes[what]++ }
		}
		{ final = $0 }
		END {
			if (!total) { print "  no first section"; bad = 1 }
			if (want == "PASS" && (last != total || closes["FAIL"])) { print "  ran " last " of " total; bad = 1 }
			if (want == "FAIL" && closes["FAIL"] != 1) { print "  no FAIL line"; bad = 1 }
			if (final != "") { print "  last line not blank"; bad = 1 }
			exit bad
		}' "$1"
}
fQuickRun(){
	nice -n 19 bash "${repoRoot}/cicd/cicd.bash" "${flags[@]}" > "${runDir}/pass.out" 2>&1  ||  { tail -20 "${runDir}/pass.out"; return 1; }
	fRunShape "${runDir}/pass.out" PASS  &&  grep -qF 'CI/CD: done; PASS' "${runDir}/pass.out" \
		&&  grep -qE '^Off: Cross-compile \+ package \(--quick\)$' "${runDir}/pass.out" \
		&&  [[ "$(grep -cE '^Jobs: [0-9]+ of [0-9]+ CPUs, load ' "${runDir}/pass.out")" == "$(grep -cE 'Step [0-9]+ of [0-9]+; Starting ' "${runDir}/pass.out")" ]]
}
lintDir="${repoRoot}/cicd/artifacts/lint"
## Names, not a count by mtime: an outer run's own log is still growing, so it can turn newer between two counts.
lintBefore="$(find "${lintDir}" -maxdepth 1 -name 'run_*.log' -printf '%f\n' 2> /dev/null | sort)"
fCheck dedq7 "a quick host run numbers every step and closes each with PASS" fQuickRun
fLogDir(){
	compgen -G "${GITNIBLET_LOG_DIR}/run_*.log" > /dev/null  ||  { echo "  no run log in ${GITNIBLET_LOG_DIR}"; return 1; }
	local after
	after="$(find "${lintDir}" -maxdepth 1 -name 'run_*.log' -printf '%f\n' 2> /dev/null | sort)"
	[[ -z "$(comm -13 <(echo "${lintBefore}") <(echo "${after}"))" ]]  ||  { echo "  a new log in ${lintDir}"; return 1; }
}
fCheck deef2 "a run's log goes to GITNIBLET_LOG_DIR, not cicd/artifacts/lint" fLogDir

## A go that always fails, so the first step does.
mkdir -p "${runDir}/bin"
printf '#!/bin/bash\nexit 3\n' > "${runDir}/bin/go"; chmod +x "${runDir}/bin/go"
fFailRun(){
	PATH="${runDir}/bin:${PATH}" nice -n 19 bash "${repoRoot}/cicd/cicd.bash" "${flags[@]}" > "${runDir}/fail.out" 2>&1  &&  return 1
	fRunShape "${runDir}/fail.out" FAIL  &&  grep -qE "^\[ ${stampRe}: Step 1 of [0-9]+; FAIL Build \(native debug\) \]$" "${runDir}/fail.out" \
		||  { tail -20 "${runDir}/fail.out"; return 1; }
}
fCheck dedq8 "a failing step closes with FAIL and the run stops" fFailRun

## A docker stand-in that logs and passes, so only the run's arguments are checked.
## Its run ends as the real run inside does, with a step's PASS line and a blank.
printf '#!/bin/bash\necho "$*" >> "%s"\n[[ "$1" != version ]] || echo 29\n[[ "$1" != run ]] || printf "%%s\\n\\n" "[ 20261025-000000.00: Step 5 of 5; PASS Security + supply-chain ]"\nexit 0\n' "${runDir}/docker.log" > "${runDir}/bin/docker"
chmod +x "${runDir}/bin/docker"
fContainerArgs(){
	local run cpus cap
	local -a ctrFlags=(-q --quick --no-sync --no-remote --no-install --no-hooks --no-publish --no-demo --no-format)
	GITNIBLET_DOCKER="${runDir}/bin/docker" nice -n 19 bash "${repoRoot}/cicd/cicd.bash" "${ctrFlags[@]}" > "${runDir}/ctr.out" 2>&1  ||  { tail -20 "${runDir}/ctr.out"; return 1; }
	run="$(grep '^run ' "${runDir}/docker.log")"
	## Each part on its own, so a new -e between them can't break it.
	[[ "${run}" =~ \ --cpus\ ([0-9]+)\ --cpu-shares\ 256\  ]]  &&  cpus="${BASH_REMATCH[1]}"
	[[ "${run}" =~ \ -e\ GITNIBLET_JOBS_CAP=([0-9]+)\  ]]  &&  cap="${BASH_REMATCH[1]}"
	[[ "${run} " == *" -e GITNIBLET_STEPS "* ]] \
		&&  [[ "${run}" =~ /etc/localtime:/etc/localtime:ro\ .*\ nice\ -n\ 19\ bash\  ]] \
		&&  [[ "${cpus:-}" == "$(( $(nproc) / 2 ))" && "${cap:-}" == "${cpus}" ]] \
		&&  grep -qF 'Container: running gitniblet-' "${runDir}/ctr.out" \
		||  { echo "  ${run}"; return 1; }
}
fCheck dedq9 "the container gets --cpus, --cpu-shares 256, the step list, the cap and nice" fContainerArgs

## Uses dedq9's output. The next section on this host follows the run inside after one blank, not two.
fOneBlank(){
	grep -qF 'PASS Security + supply-chain ]' "${runDir}/ctr.out"  ||  { echo "  no output from the run inside"; return 1; }
	! awk 'prev == "" && $0 == "" && NR > 1 { print "  2 blank lines at line " NR; bad = 1 } { prev = $0 } END { exit !bad }' "${runDir}/ctr.out"
}
fCheck deed8 "one blank line between the run in the container and the next section" fOneBlank

## The memory cap, include/mem-cap.bash. MemTotal kB | CICD_MEM_CAP | cap.
fMemPicks(){
	local row bad=0
	local -a f
	# shellcheck source=include/mem-cap.bash
	source "${inc}/mem-cap.bash"
	for row in \
		"131072000||32g" "50331648||16g" "8388608||4g" "||4g" "x||4g" "131072000|7g|7g" "131072000|7G|7g" "131072000|512m|512m" "131072000|none|"
	do
		IFS='|' read -r -a f <<< "${row}"
		__memCap="unset"
		fMemCap_Pick "${f[0]:-}" "${f[1]:-}"  ||  { echo "  ${row} refused"; bad=1; continue; }
		[[ "${__memCap}" == "${f[2]:-}" ]]  ||  { echo "  ${row} gave '${__memCap}'"; bad=1; }
	done
	for row in 24 abc 0g 7gb -1g " 7g" "7 g" NONE "x[\$(touch ${runDir}/pwned)]" "${runDir}/x[\$(touch ${runDir}/pwned)]g"; do
		! fMemCap_Pick 131072000 "${row}"  ||  { echo "  took '${row}' as '${__memCap}'"; bad=1; }
	done
	[[ ! -e "${runDir}/pwned" ]]  ||  { echo "  a cap string ran a command"; bad=1; }
	return "${bad}"
}
fCheck df2tp "the memory cap is a third of the RAM from 4g to 32g, a size with a unit, or none" fMemPicks

## The run through the docker stand-in above. GITNIBLET_MEM_SCOPE set leaves
## the scope out, so only the docker args are checked.
memFlags=(-q --quick --no-sync --no-remote --no-install --no-hooks --no-publish --no-demo --no-format)
fMemRun(){  ## CICD_MEM_CAP, or unset for the default
	: > "${runDir}/docker.log"
	if [[ "$1" == unset ]]; then
		env -u CICD_MEM_CAP GITNIBLET_MEM_SCOPE=test GITNIBLET_DOCKER="${runDir}/bin/docker" nice -n 19 bash "${repoRoot}/cicd/cicd.bash" "${memFlags[@]}" > "${runDir}/mem.out" 2>&1
	else
		CICD_MEM_CAP="$1" GITNIBLET_MEM_SCOPE=test GITNIBLET_DOCKER="${runDir}/bin/docker" nice -n 19 bash "${repoRoot}/cicd/cicd.bash" "${memFlags[@]}" > "${runDir}/mem.out" 2>&1
	fi
}
fMemCtr(){
	local run kb def
	kb="$(awk '/^MemTotal:/ { print $2 }' /proc/meminfo)"
	def=$(( kb / 3 / 1048576 )); ((def <= 32))  ||  def=32; ((def >= 4))  ||  def=4
	fMemRun unset  ||  { tail -20 "${runDir}/mem.out"; return 1; }
	run="$(grep '^run ' "${runDir}/docker.log")"
	[[ "${run}" == *" --memory ${def}g --memory-swap ${def}g --oom-score-adj 1000 "* ]]  ||  { echo "  default: ${run}"; return 1; }
	fMemRun 7g  ||  { tail -20 "${runDir}/mem.out"; return 1; }
	run="$(grep '^run ' "${runDir}/docker.log")"
	[[ "${run}" == *" --memory 7g --memory-swap 7g --oom-score-adj 1000 "* ]]  ||  { echo "  7g: ${run}"; return 1; }
	fMemRun none  ||  { tail -20 "${runDir}/mem.out"; return 1; }
	run="$(grep '^run ' "${runDir}/docker.log")"
	[[ -n "${run}" && "${run}" != *"--memory"* && "${run}" != *"--oom-score-adj"* ]]  ||  { echo "  none: ${run}"; return 1; }
}
fCheck df2tq "the container gets the cap as --memory and --memory-swap with --oom-score-adj 1000, 7g, or none" fMemCtr

## A systemd-run stand-in that logs and stops there, so the line the run
## would go on under is checked, and a bad cap is seen to start nothing.
mkdir -p "${runDir}/scope-bin"
printf '#!/bin/bash\n[[ "$*" == "--user --scope --quiet true" ]] && exit 0\necho "$*" >> "%s"\nexit 0\n' "${runDir}/scope.log" > "${runDir}/scope-bin/systemd-run"
chmod +x "${runDir}/scope-bin/systemd-run"
fMemScopeRun(){  ## CICD_MEM_CAP, then more env
	local cap="$1"; shift
	: > "${runDir}/scope.log"; : > "${runDir}/docker.log"
	env -u GITNIBLET_MEM_SCOPE -u GITNIBLET_IN_CONTAINER -u GITHUB_ACTIONS CICD_MEM_CAP="${cap}" PATH="${runDir}/scope-bin:${PATH}" GITNIBLET_DOCKER="${runDir}/bin/docker" "$@" \
		nice -n 19 bash "${repoRoot}/cicd/cicd.bash" "${memFlags[@]}" > "${runDir}/scope.out" 2>&1
}
fMemScope(){
	local want="--user --scope --quiet -p MemoryMax=7G -p MemorySwapMax=0 -p OOMPolicy=continue choom -n 1000 -- bash ${repoRoot}/cicd/cicd.bash ${memFlags[*]}"
	command -v choom > /dev/null  ||  { echo "  SKIP: no choom"; return 0; }
	fMemScopeRun 7g  ||  { tail -20 "${runDir}/scope.out"; return 1; }
	[[ "$(cat "${runDir}/scope.log")" == "${want}" ]]  ||  { echo "  7g: $(cat "${runDir}/scope.log")"; return 1; }
	fMemScopeRun none  ||  { tail -20 "${runDir}/scope.out"; return 1; }
	[[ ! -s "${runDir}/scope.log" ]]  ||  { echo "  none: $(cat "${runDir}/scope.log")"; return 1; }
	fMemScopeRun 7g GITNIBLET_MEM_SCOPE=7g  ||  { tail -20 "${runDir}/scope.out"; return 1; }
	[[ ! -s "${runDir}/scope.log" ]]  ||  { echo "  in a scope already: $(cat "${runDir}/scope.log")"; return 1; }
	fMemScopeRun 7g GITHUB_ACTIONS=true  ||  { tail -20 "${runDir}/scope.out"; return 1; }
	[[ ! -s "${runDir}/scope.log" ]]  ||  { echo "  on a hosted runner: $(cat "${runDir}/scope.log")"; return 1; }
}
fCheck df2tr "the run on this host goes once into a user scope with the cap and no swap, under choom 1000, but not on a hosted runner" fMemScope

fMemBad(){
	local bad
	for bad in 24 abc "x[\$(touch ${runDir}/pwned)]"; do
		if fMemScopeRun "${bad}"; then echo "  '${bad}' passed"; return 1; fi
		grep -qF "CICD_MEM_CAP '${bad}' isn't a size like 24g, or none." "${runDir}/scope.out"  ||  { tail -5 "${runDir}/scope.out"; return 1; }
		[[ ! -s "${runDir}/scope.log" && ! -s "${runDir}/docker.log" ]]  ||  { echo "  '${bad}' started something"; return 1; }
		! grep -q 'Step 1 of' "${runDir}/scope.out"  ||  { echo "  '${bad}' ran a step"; return 1; }
	done
	[[ ! -e "${runDir}/pwned" ]]  ||  { echo "  a cap string ran a command"; return 1; }
}
fCheck df2ts "a bad CICD_MEM_CAP fails in one line and starts nothing" fMemBad

## The real systemd-run, where there's a user systemd: a docker stand-in that
## won't answer reads the cap of the cgroup the run put it in. The go on PATH
## fails, so the run stops at its first step.
printf '#!/bin/bash\nif [[ "$1" == version ]]; then cg="$(cut -d: -f3 /proc/self/cgroup | head -1)"; cat "/sys/fs/cgroup${cg}/memory.max" "/sys/fs/cgroup${cg}/memory.swap.max" /proc/self/oom_score_adj > "%s"; fi\nexit 1\n' "${runDir}/live.txt" > "${runDir}/bin/docker-live"
chmod +x "${runDir}/bin/docker-live"
fMemLive(){
	systemd-run --user --scope --quiet true > /dev/null 2>&1 && command -v choom > /dev/null  ||  { echo "  SKIP: no user systemd here"; return 0; }
	env -u GITNIBLET_MEM_SCOPE -u GITNIBLET_IN_CONTAINER -u GITHUB_ACTIONS CICD_MEM_CAP=7g GITNIBLET_DOCKER="${runDir}/bin/docker-live" PATH="${runDir}/bin:${PATH}" \
		nice -n 19 bash "${repoRoot}/cicd/cicd.bash" "${memFlags[@]}" > "${runDir}/live.out" 2>&1
	[[ "$(tr '\n' ' ' < "${runDir}/live.txt" 2> /dev/null)" == "$((7 * 1024 * 1024 * 1024)) 0 1000 " ]]  ||  { echo "  got: $(cat "${runDir}/live.txt" 2> /dev/null)"; return 1; }
}
fCheck df2tt "this box: the host run sits in a scope capped at 7G with no swap, at oom_score_adj 1000" fMemLive

exit $((fails > 0))


##	History:
##		- 20261025 JC: Created.
##		- 20261025 JC: One blank after the run in the container.
##		- 20261025 JC: Run logs go in the test's folder.
##		- 20261026 JC: dedq9 checks each container arg on its own, so a new -e between them is fine.
##		- 20261109 JC: The memory cap, df2tp to df2tt.
