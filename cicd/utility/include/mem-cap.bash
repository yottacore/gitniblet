#!/bin/bash
#  shellcheck disable=2034  ## 'appears unused.' memCap, ctrMem and memScope are for the scripts that source this.

## Purpose:
##	- A memory cap for CI steps, so a runaway step dies alone. On 2026-11-08 a
##	  CI container of another project took 67.7 GB plus 18.7 GB of swap, and
##	  earlyoom killed the desktop session instead, since a root-owned container
##	  ranks below the user's own apps.
##	- CICD_MEM_CAP sets it: a docker size such as 24g, or none for no cap.
##	  Unset or empty, it's a third of the RAM, from 4g to 32g. Anything else is
##	  refused, never run uncapped. A step killed at the cap exits 137.
##	- fMemCap: sets memCap (lower case, empty for none) and ctrMem, the docker
##	  run args: the cap with no swap, first in line for the OOM killer.
##	  Returns 1 on a bad CICD_MEM_CAP.
##	- fMemCap_Scope: sets memScope to the prefix that runs a host command in a
##	  user scope with the same cap and no swap, under choom 1000. Empty for no
##	  cap, on a hosted runner, or where there's no user systemd or choom
##	  (macOS, FreeBSD, a bare CI runner), so the command runs as before.
##	- No step here needs a higher default. The peaks on b23 to 2026-11-08, page
##	  cache included: floss's pipeline container 22.0 GB (CodeQL), enterprise's
##	  5.1 GB, vendor's 2.8 GB, issue-tracker's 0.2 GB.
##	- Source this file; do not execute it.
## History: At bottom of script.

##	Copyright © 2026 Jim Collier [ID: 2უNაɘ«҂թȹɤξπ๙¿ձϖ]
##	Licensed under The MIT License (MIT). Full text at:
##		https://mit-license.org/
##	SPDX-License-Identifier: MIT

memCap=""
ctrMem=()
memScope=()

## Sets __memCap for <MemTotal in kB> <CICD_MEM_CAP>, with no forks, so it can
## be checked on its own. Empty for none. Returns 1 for anything not a size.
fMemCap_Pick(){
	local kb="${1:-}" cap="${2:-}"
	local -i gb=0
	__memCap=""
	[[ "${cap}" != "none" ]]  ||  return 0
	if [[ -z "${cap}" ]]; then
		[[ "${kb}" =~ ^[0-9]{1,15}$ ]]  &&  gb=$(( 10#${kb} / 3 / 1048576 ))
		((gb <= 32))  ||  gb=32
		((gb >= 4))   ||  gb=4
		cap="${gb}g"
	fi
	## Matched as text, never read as arithmetic, so x[$(cmd)] can't run. A
	## unit is required, since a bare number is bytes to docker and systemd.
	[[ "${cap}" =~ ^[1-9][0-9]{0,14}[kmgKMG]$ ]]  ||  return 1
	__memCap="${cap,,}"
}

fMemCap(){
	local key val kb=""
	if [[ -r /proc/meminfo ]]; then
		while read -r key val _; do
			[[ "${key}" != "MemTotal:" ]]  ||  { kb="${val}"; break; }
		done < /proc/meminfo
	fi
	fMemCap_Pick "${kb}" "${CICD_MEM_CAP:-}"  ||  return 1
	memCap="${__memCap}"
	ctrMem=()
	[[ -z "${memCap}" ]]  ||  ctrMem=(--memory "${memCap}" --memory-swap "${memCap}" --oom-score-adj 1000)
}

## systemd wants the unit upper case. OOMPolicy continue, so a step the kernel
## kills fails on its own, and the run's cleanup still runs. Never on a hosted
## runner, where the default would be a third of a small VM's RAM.
fMemCap_Scope(){
	memScope=()
	[[ -n "${memCap}" ]]  ||  return 0
	[[ "${GITHUB_ACTIONS:-}" != "true" ]]   ||  return 0
	command -v choom >/dev/null 2>&1        ||  return 0
	command -v systemd-run >/dev/null 2>&1  ||  return 0
	systemd-run --user --scope --quiet true >/dev/null 2>&1  ||  return 0
	memScope=(systemd-run --user --scope --quiet -p "MemoryMax=${memCap^^}" -p MemorySwapMax=0 -p OOMPolicy=continue choom -n 1000 --)
}


##	History:
##		- 20261109: Created.
