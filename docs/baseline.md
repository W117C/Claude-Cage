# Claude Cage baseline

Collected by `scripts/collect-baseline.py`. Every number below was measured on the machine named in the table; none of them was estimated.

| Field | Value |
| --- | --- |
| Collected at | 2026-12-26T20:46:20+0800 |
| Machine | ZEdeMacBook-Pro.local |
| OS | macOS-27.3-arm64-arm-64bit |
| CPU | arm (8 cores) |
| Go | go version go1.27.5 darwin/arm64 |
| hyperfine | hyperfine 2.0.0 |
| Build | `make cage` |
| Load average (1 min) | 17.76 (2.22 per core) |
| Machine state | busy: the times below are decided by the load, not by the binary |

## Binary size (release)

| Field | Value |
| --- | --- |
| Bytes | 86752928 |
| MiB | 82.734 |
| Command | `make cage` |

## CLI start-up latency

| Field | Value |
| --- | --- |
| p50 | 37.441 ms |
| p90 | 63.322 ms |
| p99 | 71.803 ms |
| Mean | 41.501 ms |
| Min / max | 28.425 / 71.803 ms |
| Spread (all runs) | 30.69% |
| Spread (trimmed) | 22.36% |
| Spread (robust) | 19.93% |
| Runs | 20 |
| Command | `/opt/homebrew/bin/hyperfine -w 3 -r 20 --export-json /Users/ze/.config/alma/scratch/tmpudx5xgvh/hyperfine.json -- sh -c '/Users/ze/Downloads/claude/cc/_output/bin/cage version >/dev/null'` |
| Note | the CLI lives for about 38.204 ms, so the process creation and the scheduler dominate the spread; the trimmed CV is the one to judge |

## Memory, measure 1: host RSS

| Field | Value |
| --- | --- |
| Peak RSS | 41172992 bytes (39.266 MiB) |
| Command | `/usr/bin/time -l /Users/ze/Downloads/claude/cc/_output/bin/cage version` |
| Note | the CLI's peak, not the workbench's steady state |

## Memory, measure 2: guest PSS

| Field | Value |
| --- | --- |
| Status | unavailable: needs a running guest; run scripts/bench-guest-probe.py inside it |

## Memory, measure 3: VM .memory

| Field | Value |
| --- | --- |
| Status | unavailable: no Lima home at /Users/ze/.lima; no instance is configured on this machine |

## Guard decision latency

| Field | Value |
| --- | --- |
| Cost per decision | 74744672.0 ns |
| Folder size measured | 25000 entries |
| In milliseconds | 74.7447 ms |
| Command | `/opt/homebrew/bin/go test -run ^$ -bench BenchmarkGuardHolds -benchmem ./internal/guard/` |
| Note | the benchmark's test binary; never compared with the release binary's size |

## Cold start, by phase

Status: unavailable: needs a running guest; the host records the stages in the diagnostics log

To collect it: `start the environment, then read the 'startup-timing' record in the diagnostics log`

## First screen

| Entry point | Raw (KiB) | Gzipped (KiB) |
| --- | --- | --- |
| desktop | 1241.7 | 363.8 |
| mobile | 501.1 | 169.6 |

## Acceptance: the same machine, three times

| Field | Value |
| --- | --- |
| Repetitions | 3 |
| Spread between the repetitions | 2.53% |
| Spread inside one repetition (robust) | 2.92% |
| Limit | 5.0% |
| Verdict | to_be_measured_again |
| Reason | the machine was busy (load 2.22 per core); the times are decided by the load |

## Still to collect

| Measure | Why | How |
| --- | --- | --- |
| guest_pss | needs a running guest; run scripts/bench-guest-probe.py inside it | `cage run python3 - < scripts/bench-guest-probe.py --seconds 30` |
| vm_memory | no Lima home at /Users/ze/.lima; no instance is configured on this machine | - |
| cold_start | needs a running guest; the host records the stages in the diagnostics log | `start the environment, then read the 'startup-timing' record in the diagnostics log` |
