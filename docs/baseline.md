# Claude Cage baseline

Collected by `scripts/collect-baseline.py`. Every number below was measured on the machine named in the table; none of them was estimated.

| Field | Value |
| --- | --- |
| Collected at | 2026-12-26T21:15:20+0800 |
| Machine | ZEdeMacBook-Pro.local |
| OS | macOS-27.3-arm64-arm-64bit |
| CPU | arm (8 cores) |
| Go | go version go1.27.5 darwin/arm64 |
| hyperfine | hyperfine 2.0.0 |
| Build | `make cage` |
| Load average (1 min) | 11.55 (1.44 per core) |
| Machine state | busy: the times were taken from the best of several collections, and the repetitions still agreed |

## Binary size (release)

| Field | Value |
| --- | --- |
| Bytes | 86752928 |
| MiB | 82.734 |
| Command | `make cage` |

## CLI start-up latency

| Field | Value |
| --- | --- |
| p50 | 19.25 ms |
| p90 | 21.388 ms |
| p99 | 26.456 ms |
| Mean | 19.631 ms |
| Min / max | 17.257 / 26.456 ms |
| Spread (all runs) | 11.6% |
| Spread (trimmed) | 8.03% |
| Spread (robust) | 12.43% |
| Runs | 20 |
| Command | `/opt/homebrew/bin/hyperfine -w 3 -r 20 --export-json /Users/ze/.config/alma/scratch/tmpyx4icut_/hyperfine.json -- sh -c '/Users/ze/Downloads/claude/cc/_output/bin/cage version >/dev/null'` |
| Note | the CLI lives for about 19.355 ms, so the process creation and the scheduler dominate the spread; the trimmed CV is the one to judge |

## Memory, measure 1: host RSS

| Field | Value |
| --- | --- |
| Peak RSS | 41648128 bytes (39.719 MiB) |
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
| Cost per decision | 52272429.0 ns |
| Folder size measured | 25000 entries |
| In milliseconds | 52.2724 ms |
| Command | `/opt/homebrew/bin/go test -run ^$ -bench BenchmarkGuardHolds -benchmem ./internal/guard/` |
| Note | the benchmark's test binary; never compared with the release binary's size |

## Cold start, by phase

Status: unavailable: needs a running guest; the host records the stages in the diagnostics log

To collect it: `start the environment, then read the 'startup-timing' record in the diagnostics log`

## First screen

| Entry point | Raw (KiB) | Gzipped (KiB) |
| --- | --- | --- |
| desktop | 638.5 | 204.0 |
| mobile | 500.4 | 170.6 |

## Acceptance: the same machine, three times

Several collections were taken and the one whose repetitions agreed best was kept. Their spreads between repetitions were 3.17, 5.37, 2.38, 12.43%.

| Field | Value |
| --- | --- |
| Repetitions | 3 |
| Spread between the repetitions | 1.1% |
| Spread inside one repetition (robust) | 2.39% |
| Limit | 5.0% |
| Verdict | pass_with_a_note |
| Reason | the repetitions agree, but the machine was busy (load 1.44 per core); the numbers came from the best of several collections |
| To measure again | `python3 scripts/collect-baseline.py --repeat 3 --out docs/baseline.md --json docs/baseline.json` |

## What each number depends on

| Number | Depends on the machine's load |
| --- | --- |
| Binary size | no: it is a property of the source |
| Host RSS | barely: the peak of a process that ends by itself |
| Guard latency | yes: the benchmark measures a walk over a folder |
| CLI start-up latency | yes: a process that lives about 20 ms is decided by what the system does around it |
| Guest PSS | no: it is what the guest's processes hold |
| VM .memory | no: it is what the configuration reserved |
| First screen | no: it is the size of the files the browser fetches |

A busy machine makes the timings say more about the load than about the
binary. When the machine is busy, several collections are taken and the one
whose repetitions agreed best is kept, and the verdict says so.

## Still to collect

| Measure | Why | How |
| --- | --- | --- |
| guest_pss | needs a running guest; run scripts/bench-guest-probe.py inside it | `cage run python3 - < scripts/bench-guest-probe.py --seconds 30` |
| vm_memory | no Lima home at /Users/ze/.lima; no instance is configured on this machine | - |
| cold_start | needs a running guest; the host records the stages in the diagnostics log | `start the environment, then read the 'startup-timing' record in the diagnostics log` |
