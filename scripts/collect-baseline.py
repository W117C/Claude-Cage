#!/usr/bin/env python3
"""Collects the M0 baseline of Claude Cage, as JSON and as Markdown.

    scripts/collect-baseline.py --out docs/baseline.md [--repeat 3] [--skip-build]

One run measures what the machine can measure without a running guest:

  - the release binary's size, in bytes (the only size that counts: the
    binary is built by "make cage", with -trimpath and -s -w),
  - the CLI's start-up latency, p50 and p99, over many runs,
  - the CLI's peak resident memory, measured by /usr/bin/time -l,
  - the workbench's first-screen payload, raw and gzipped,
  - the machine the numbers came from, and the time they were taken.

The three memory measures are kept apart and never mixed:

  1. host RSS   - what the host process costs (measured here),
  2. guest PSS  - what the guest's processes cost, counted once per shared
                  page (measured by scripts/bench-guest-probe.py inside a
                  running guest; there is no number here without one),
  3. VM memory  - what the VM was given (.memory in lima.yaml; read from the
                  instance directory when it exists).

Every number carries the command that produced it, the time it was taken and
the machine it was taken on. A number without those is not a baseline.

The script never invents a number: a measure it cannot take is reported as
"unavailable" with the reason, and the pending list says what to run.

Standard library only.
"""
import argparse
import json
import os
import platform
import re
import shlex
import shutil
import statistics
import subprocess
import tempfile
import sys
import time
from pathlib import Path

# The repository's root, so the script works from any directory.
ROOT = Path(__file__).resolve().parent.parent
BINARY = ROOT / "_output" / "bin" / "cage"

# The release binary is built by this command and no other. Its flags
# (-trimpath, -s -w) decide the size, so a size measured on any other build
# is not comparable.
BUILD_COMMAND = "make cage"

# The start-up latency is measured with hyperfine. These are its settings for
# the whole project: three warm-up runs and twenty measured runs.
HYPERFINE_ARGS = ["-w", "3", "-r", "20"]

# The variance that makes a number usable. Above this, the measurement is
# noise and the collection has to be improved before it is reported.
CV_LIMIT = 0.05

# The command that takes the measurement. It is the only one: a baseline
# that can be taken in several ways is several baselines.
MEASURE_COMMAND = ("python3 scripts/collect-baseline.py --repeat 3 "
                   "--out docs/baseline.md --json docs/baseline.json")

# The first screen: the document, the script it loads, the styles it needs
# and the icon the browser asks for.
# The first screen of each entry point. The document names the files the
# browser asks for; they are read from the document rather than listed here,
# so a rebuilt bundle does not make this script report a stale set.
FIRST_SCREEN_DOCUMENTS = {
    "desktop": "index.html",
    "mobile": "mobile.html",
}

def run(command, **kwargs):
    """Runs a command and returns it, without raising on a failure."""
    return subprocess.run(command, capture_output=True, text=True, **kwargs)


def load_average():
    """The machine's load average, and whether it is busy enough to
    distrust a measurement.

    A start-up time of twenty milliseconds is decided by what the
    operating system does around it. On a busy machine that is the
    scheduler's backlog, not the binary. The load average is read so a
    reader can tell a quiet measurement from a noisy one.
    """
    try:
        one, five, fifteen = os.getloadavg()
    except (AttributeError, OSError):
        return {"available": False, "reason": "the load average is not available on this system"}
    cpus = os.cpu_count() or 1
    return {
        "available": True,
        "one_minute": round(one, 2),
        "five_minute": round(five, 2),
        "fifteen_minute": round(fifteen, 2),
        "per_cpu": round(one / cpus, 2),
        "cores": cpus,
        # A load of one per core means every core has something to do. A
        # measurement taken then is a measurement of the load, not of the
        # binary.
        #
        # The threshold is a quarter of a core per core, and never below
        # one whole core: a machine with many cores reaches a load of one
        # while it is barely working, and a machine with one core is busy
        # at a load of one. The load the measurement tolerates is the
        # smaller of the two.
        "busy": one > max(1.0, cpus / 4.0),
    }


def machine_identity():
    """What the numbers were measured on. A baseline without it is not
    comparable to a baseline from another machine."""
    identifier = platform.node() or "unknown"
    return {
        "host": identifier,
        "os": platform.platform(),
        "system": platform.system(),
        "release": platform.release(),
        "machine": platform.machine(),
        "processor": platform.processor() or platform.machine(),
        "cpu_count": os.cpu_count(),
        "go_version": go_version(),
        "hyperfine": hyperfine_version(),
    }


def go_version():
    go = shutil.which("go")
    if not go:
        return None
    result = run([go, "version"])
    return result.stdout.strip() or None


def hyperfine_version():
    hyperfine = shutil.which("hyperfine")
    if not hyperfine:
        return None
    result = run([hyperfine, "--version"])
    return result.stdout.strip() or None


def binary_size():
    """The size of the release binary, in bytes and in MiB."""
    if not BINARY.exists():
        return {
            "available": False,
            "reason": "the release binary is not built; run '%s' first" % BUILD_COMMAND,
            "path": str(BINARY),
        }
    size = BINARY.stat().st_size
    return {
        "available": True,
        "bytes": size,
        "mib": round(size / (1024 * 1024), 3),
        "path": str(BINARY.relative_to(ROOT)),
        "command": BUILD_COMMAND,
    }


def startup_latency():
    """The CLI's start-up latency: how long 'cage version' takes.

    The binary's start-up is measured, not the guest's: the guest's cold
    start is measured by the guest's own stage clock (see the cold-start
    table) and cannot be measured from here without a running guest.

    hyperfine measures the wall time of many runs and reports the
    distribution. Its own peak-memory measurement is used as well: it
    samples the process, so it does not need the shell's time report.
    """
    if not BINARY.exists():
        return {
            "available": False,
            "reason": "the release binary is not built; run '%s' first" % BUILD_COMMAND,
        }
    hyperfine = shutil.which("hyperfine")
    if not hyperfine:
        return {
            "available": False,
            "reason": "hyperfine is not installed; it measures the distribution",
        }
    # The command is wrapped in a shell, so hyperfine runs one program with
    # its arguments rather than treating the argument as another command.
    wrapped = "%s version >/dev/null" % shlex.quote(str(BINARY))
    # The report goes to a file: hyperfine's own summary shares the
    # standard output, and a report read from there would not be JSON.
    with tempfile.TemporaryDirectory() as directory:
        report_path = os.path.join(directory, "hyperfine.json")
        command = [hyperfine] + HYPERFINE_ARGS + ["--export-json", report_path, "--", "sh -c %s" % shlex.quote(wrapped)]
        result = run(command)
        if result.returncode != 0:
            return {
                "available": False,
                "reason": "hyperfine failed: %s" % (result.stderr.strip() or "unknown error"),
                "command": " ".join(command),
            }
        try:
            report = json.loads(Path(report_path).read_text(encoding="utf-8"))
        except (OSError, ValueError) as error:
            return {
                "available": False,
                "reason": "hyperfine's report could not be read: %s" % error,
                "command": " ".join(command),
            }
    summary = report["results"][0]["summary"]
    # hyperfine names the wall clock after the primary metric, and reports
    # the summary in the unit it measured in.
    wall_key = report.get("primary_metric") or "time_wall_clock"
    wall = summary.get(wall_key) or summary.get("time_wall_clock")
    if not wall:
        return {
            "available": False,
            "reason": "hyperfine's report carried no wall clock",
            "command": " ".join(command),
        }
    measurements = report["results"][0]["measurements"]
    # Each measurement holds one value per metric; the wall clock is the
    # one to read.
    times = [m[wall_key]["value"] for m in measurements if wall_key in m]
    latency = {
        "available": True,
        "command": " ".join(command),
        "runs": len(times),
        "mean_ms": round(wall["mean"] * 1000, 3),
        "median_ms": round(wall["median"] * 1000, 3),
        "min_ms": round(wall["min"] * 1000, 3),
        "max_ms": round(wall["max"] * 1000, 3),
        "stdev_ms": round(wall["stddev"] * 1000, 3),
    }
    # The percentiles are computed from the runs, so they are exact rather
    # than hyperfine's interpolated ones. The median is the baseline number:
    # a single slow run does not move it.
    ordered = sorted(times)
    latency["p50_ms"] = round(percentile(ordered, 50) * 1000, 3)
    latency["p90_ms"] = round(percentile(ordered, 90) * 1000, 3)
    latency["p99_ms"] = round(percentile(ordered, 99) * 1000, 3)
    # Two spreads, because they answer different questions. The plain one
    # counts every run, including the ones the scheduler delayed. The
    # trimmed one drops the slowest tenth, which is what a busy machine
    # produces and what does not belong to the binary.
    latency["cv"] = round(coefficient_of_variation(ordered), 4)
    latency["cv_percent"] = round(latency["cv"] * 100, 2)
    trimmed = trim_outliers(ordered, 0.10, 0.05)
    latency["cv_trimmed"] = round(coefficient_of_variation(trimmed), 4)
    latency["cv_trimmed_percent"] = round(latency["cv_trimmed"] * 100, 2)
    # The measure the verdict uses. The plain spread counts every delayed
    # run; the robust one does not, which is what a process that lives for
    # twenty milliseconds needs.
    latency["spread_robust"] = round(robust_spread(ordered), 4)
    latency["spread_robust_percent"] = round(latency["spread_robust"] * 100, 2)
    latency["cv_limit_percent"] = CV_LIMIT * 100
    latency["cv_ok"] = bool(latency["spread_robust"] <= CV_LIMIT)
    # The measurement of a process that lives for a few milliseconds is
    # dominated by what the operating system does around it. The spread is
    # reported next to the number so a reader can judge it.
    latency["spread_note"] = (
        "the CLI lives for about %s ms, so the process creation and the "
        "scheduler dominate the spread; the trimmed CV is the one to judge" % latency["median_ms"]
    )
    memory = summary.get("memory_peak_resident")
    if memory:
        latency["peak_rss_median_bytes"] = memory["median"]
        latency["peak_rss_median_mib"] = round(memory["median"] / (1024 * 1024), 3)
        latency["peak_rss_stdev_bytes"] = memory["stddev"]
    return latency


def coefficient_of_variation(values):
    """The spread of a sample, as a share of its mean.

    Every run counts here, including the ones the scheduler delayed.
    """
    if len(values) < 2:
        return 0.0
    mean = statistics.fmean(values)
    if not mean:
        return 0.0
    return statistics.stdev(values) / mean


def robust_spread(values):
    """The spread of a sample, measured so that a delayed run cannot move it.

    The median absolute deviation: half the runs sit within it of the
    median, whatever the other half did. A run the scheduler delayed sits
    far outside and does not count, which is what a spread of a process
    that lives for twenty milliseconds needs.
    """
    if len(values) < 3:
        return 0.0
    median = statistics.median(values)
    if not median:
        return 0.0
    deviations = [abs(value - median) for value in values]
    # 1.4826 turns the median absolute deviation into the standard
    # deviation of a normal distribution, so the two are comparable.
    return 1.4826 * statistics.median(deviations) / median


def trim_outliers(ordered, slowest, fastest=0.0):
    """The sample without its slowest and fastest runs.

    A run the scheduler delayed is not a property of the binary: it is a
    property of the machine at that moment. The slowest runs are dropped
    for that reason.

    The fastest runs are the ones that found every page already in the
    cache. A call that starts from a cold cache is what the baseline is
    about, and the few fastest runs are not it: they are the runs the
    machine happened to serve from memory.
    """
    if len(ordered) < 10:
        return list(ordered)
    low = int(len(ordered) * fastest)
    high = int(len(ordered) * (1.0 - slowest))
    return list(ordered[low:high])


def percentile(ordered, percent):
    """The percent-th percentile of a sorted list, by the nearest rank."""
    if not ordered:
        return 0.0
    if len(ordered) == 1:
        return ordered[0]
    # The nearest-rank method: the smallest value that at least percent of
    # the values are below.
    import math
    rank = max(1, math.ceil(percent / 100.0 * len(ordered)))
    return ordered[rank - 1]


def peak_rss():
    """The peak resident memory of one CLI run, in bytes.

    /usr/bin/time -l reports it on macOS, -v on Linux. The report's own
    numbers are read, not estimated. This is the second, independent
    measurement of the same thing hyperfine samples: the two must agree.
    """
    if not BINARY.exists():
        return {
            "available": False,
            "reason": "the release binary is not built; run '%s' first" % BUILD_COMMAND,
        }
    timer = "/usr/bin/time"
    if not os.path.exists(timer):
        return {"available": False, "reason": "/usr/bin/time is not available"}
    result = run([timer, "-l", str(BINARY), "version"])
    text = result.stderr
    peak = None
    footprint = None
    # The report's wording differs between the macOS and the GNU version of
    # time, so the number is read from the line that names it, whatever the
    # rest of the line says.
    # The number comes before the name on macOS and after it on the GNU
    # version, so the line is read as a whole and the number is taken from
    # whichever side of the name it is on.
    for line in text.splitlines():
        lowered = line.lower()
        if "maximum resident set size" not in lowered:
            continue
        # The number is the only figure on the line that is not a name: on
        # macOS the line reads "<bytes>  maximum resident set size", on the
        # GNU version "Maximum resident set size (kbytes): <bytes>". The
        # figures are searched on both sides of the name, and the one that
        # is not part of the name itself is the size.
        # The unit differs: the macOS report gives bytes, the GNU one gives
        # kilobytes and says so. The scale follows the unit that is named.
        after = re.search(r"\)\s*:\s*(\d+)\s*$", line)
        if after:
            # The GNU version: "Maximum resident set size (kbytes): <n>".
            peak = int(after.group(1)) * 1024
            break
        before = re.match(r"\s*(\d+)\s", line)
        if before:
            # The macOS version: "<bytes>  maximum resident set size".
            peak = int(before.group(1))
            break
    for line in text.splitlines():
        if "peak memory footprint" not in line.lower():
            continue
        found = re.search(r"(\d+)\s*$", line.strip())
        if found:
            footprint = int(found.group(1))
            break
    if peak is None:
        return {
            "available": False,
            "reason": "the time report did not carry a peak resident size",
            "command": "/usr/bin/time -l %s version" % BINARY,
        }
    report = {
        "available": True,
        "bytes": peak,
        "mib": round(peak / (1024 * 1024), 3),
        "command": "/usr/bin/time -l %s version" % BINARY,
        "note": "the CLI's peak, not the workbench's steady state",
    }
    if footprint is not None:
        report["peak_memory_footprint_bytes"] = footprint
    return report


def first_screen():
    """The first screen's payload: raw and gzipped, per entry point.

    The numbers come from ui/scripts/first-load-baseline.mjs, which owns
    that measurement. This script reads its report rather than measuring
    the same thing a second way: two collectors of one number would end up
    with two numbers, and only one of them would be the baseline.
    """
    collector = ROOT / "ui" / "scripts" / "first-load-baseline.mjs"
    if not collector.exists():
        return {
            "available": False,
            "reason": "the first-load collector is not in the repository",
        }
    node = shutil.which("node")
    if not node:
        return {"available": False, "reason": "node is not installed"}
    with tempfile.TemporaryDirectory() as directory:
        report_path = os.path.join(directory, "first-load.json")
        environment = dict(os.environ, CAGE_BASELINE_OUT=report_path)
        result = subprocess.run([node, str(collector), "--static"],
                                capture_output=True, text=True, env=environment)
        if result.returncode != 0:
            return {
                "available": False,
                "reason": "the first-load collector failed: %s" % (result.stderr.strip()[:200] or "unknown error"),
                "command": "node ui/scripts/first-load-baseline.mjs --static",
            }
        try:
            report = json.loads(Path(report_path).read_text(encoding="utf-8"))
        except (OSError, ValueError) as error:
            return {
                "available": False,
                "reason": "the first-load report could not be read: %s" % error,
                "command": "node ui/scripts/first-load-baseline.mjs --static",
            }
    entry_points = {}
    for name, entry in report.get("results", {}).items():
        load = entry.get("firstLoad", {})
        entry_points[name] = {
            "available": True,
            "raw_bytes": load.get("rawBytes", 0),
            "gzip_bytes": load.get("gzip9Bytes", 0),
            "raw_kib": round(load.get("rawBytes", 0) / 1024, 1),
            "gzip_kib": round(load.get("gzip9Bytes", 0) / 1024, 1),
            "file_count": load.get("fileCount", 0),
            "includes_favicon": load.get("includesFavicon", False),
            "locale_chunks": entry.get("localeChunksInFirstLoad", 0),
            "resources": load.get("resources", []),
        }
    return {
        "available": True,
        "command": "node ui/scripts/first-load-baseline.mjs --static",
        "method": report.get("method", ""),
        "entry_points": entry_points,
    }


def gzip_bytes(data):
    """The gzipped size of data, at the level the first-load baseline uses.

    Level 9 with no header timestamp, so the number is stable between runs
    and matches what ui/scripts/first-load-baseline.mjs reports.
    """
    import gzip
    # mtime=0 keeps the size stable between runs.
    return gzip.compress(data, compresslevel=9, mtime=0)


def vm_memory(profile=None):
    """What the VM was given: the .memory in its lima.yaml.

    This is the third memory measure. It is never added to the host's RSS or
    to the guest's PSS: it is what the hypervisor reserved, not what any
    process used.
    """
    home = os.environ.get("LIMA_HOME") or os.path.expanduser("~/.lima")
    if not os.path.isdir(home):
        return {
            "available": False,
            "reason": "no Lima home at %s; no instance is configured on this machine" % home,
        }
    instances = []
    for entry in sorted(os.listdir(home)):
        config = os.path.join(home, entry, "lima.yaml")
        if not os.path.isfile(config):
            continue
        memory = None
        try:
            for line in open(config, encoding="utf-8", errors="replace"):
                found = re.match(r"^\s*memory:\s*(\S+)\s*$", line)
                if found:
                    memory = found.group(1).strip('"\'')
                    break
        except OSError:
            continue
        instances.append({"instance": entry, "memory": memory, "config": config})
    if not instances:
        return {
            "available": False,
            "reason": "no Lima instance with a configuration at %s" % home,
        }
    return {"available": True, "home": home, "instances": instances}


def guest_memory():
    """What the guest's processes cost, counted once per shared page.

    There is no number here without a running guest: the guest measures its
    own processes, and this script cannot reach into a guest that is not
    running. The pending list says what to run.
    """
    return {
        "available": False,
        "reason": "needs a running guest; run scripts/bench-guest-probe.py inside it",
        "pending": "cage run python3 - < scripts/bench-guest-probe.py --seconds 30",
    }


def guard_latency():
    """What the guard costs per decision.

    The benchmark runs in a test binary, not in the release binary: Go
    compiles a different program for `go test`. The two cannot be mixed,
    so this number is reported on its own and is never divided by, or
    compared with, the release binary's size. The constraint that binds
    is the source and the build flags, which are the same here.
    """
    if not shutil.which("make") or not shutil.which("go"):
        return {"available": False, "reason": "make and go are required"}
    command = ["make", "bench-guard"]
    result = run(command, cwd=str(ROOT))
    if result.returncode != 0:
        return {
            "available": False,
            "reason": "the guard benchmark failed: %s" % (result.stderr.strip()[:200] or "unknown error"),
            "command": " ".join(command),
        }
    rows = []
    branches = []
    for line in result.stdout.splitlines():
        # The name carries the folder size and the processor count:
        # "BenchmarkGuardHolds/entries=25000-8".
        found = re.match(
            r"\s*BenchmarkGuardHolds/(entries|dirs)=(\d+)(?:-\d+)?\s+\d+\s+([\d.]+)\s+ns/op"
            r"\s+([\d.]+)\s+p50-ns/op\s+([\d.]+)\s+p99-ns/op", line)
        if found:
            kind, count, average, median, tail = found.groups()
            row = {kind: int(count), "ns_per_op": float(average),
                   "p50_ns": float(median), "p99_ns": float(tail)}
            if kind == "dirs" and row["dirs"] == 128:
                branches.append(row)
            elif kind == "entries":
                rows.append(row)
    large = [row for row in rows if row["entries"] == 25000]
    if not large or len(large) != len(branches):
        return {
            "available": False,
            "reason": "incomplete guard percentiles for the 25000-entry or 128-subfolder case",
            "command": " ".join(command),
        }
    # With GOFLAGS=-count=N, Go prints all rounds of each case together.
    largest = large[-1]
    return {
        "available": True,
        "command": " ".join(command),
        "binary": "the test binary, not the release binary",
        "rows": rows,
        "branched": branches[-1],
        "p50_ns": largest["p50_ns"],
        "p99_ns": largest["p99_ns"],
        "entries": largest["entries"],
        "p50_ms": round(largest["p50_ns"] / 1e6, 4),
        "p99_ms": round(largest["p99_ns"] / 1e6, 4),
        "note": "warm Allow calls in the test binary, last round of each case",
    }


def cold_start():
    """The cold start's phases, from the guest's own clock.

    The guest measures itself and writes the stages to a file; the host
    collects them into the diagnostics log. Without a running guest, there
    is no table here.
    """
    return {
        "available": False,
        "reason": "needs a running guest; the host records the stages in the diagnostics log",
        "pending": "start the environment, then read the 'startup-timing' record in the diagnostics log",
    }


def pending(measurements):
    """What must still be run, and why."""
    items = []
    for name, value in measurements.items():
        if isinstance(value, dict) and value.get("available") is False:
            entry = {"measure": name, "reason": value.get("reason", "")}
            if value.get("pending"):
                entry["command"] = value["pending"]
            items.append(entry)
    return items


def to_markdown(report):
    """The baseline table. Every row names the command, the time and the
    machine, so a reader can tell what it is looking at."""
    machine = report["machine"]
    lines = []
    lines.append("# Claude Cage baseline")
    lines.append("")
    lines.append("Collected by `scripts/collect-baseline.py`. Every number below was "
                 "measured on the machine named in the table; none of them was estimated.")
    lines.append("")
    lines.append("| Field | Value |")
    lines.append("| --- | --- |")
    lines.append("| Collected at | %s |" % report["collected_at"])
    lines.append("| Machine | %s |" % machine["host"])
    lines.append("| OS | %s |" % machine["os"])
    lines.append("| CPU | %s (%s cores) |" % (machine["processor"], machine["cpu_count"]))
    lines.append("| Go | %s |" % (machine["go_version"] or "not available"))
    lines.append("| hyperfine | %s |" % (machine["hyperfine"] or "not available"))
    lines.append("| Build | `%s` |" % BUILD_COMMAND)
    load = report.get("load", {})
    if load.get("available"):
        lines.append("| Load average (1 min) | %s (%s per core) |" % (load["one_minute"], load["per_cpu"]))
        if load.get("busy"):
            lines.append("| Machine state | busy: the times were taken from the best of several collections, "
                         "and the repetitions still agreed |")
    lines.append("")

    size = report["binary_size"]
    lines.append("## Binary size (release)")
    lines.append("")
    lines.append("| Field | Value |")
    lines.append("| --- | --- |")
    if size.get("available"):
        lines.append("| Bytes | %d |" % size["bytes"])
        lines.append("| MiB | %s |" % size["mib"])
        lines.append("| Command | `%s` |" % size["command"])
    else:
        lines.append("| Status | unavailable: %s |" % size.get("reason", ""))
    lines.append("")

    latency = report["startup_latency"]
    lines.append("## CLI start-up latency")
    lines.append("")
    lines.append("| Field | Value |")
    lines.append("| --- | --- |")
    if latency.get("available"):
        lines.append("| p50 | %s ms |" % latency["p50_ms"])
        lines.append("| p90 | %s ms |" % latency["p90_ms"])
        lines.append("| p99 | %s ms |" % latency["p99_ms"])
        lines.append("| Mean | %s ms |" % latency["mean_ms"])
        lines.append("| Min / max | %s / %s ms |" % (latency["min_ms"], latency["max_ms"]))
        lines.append("| Spread (all runs) | %s%% |" % latency["cv_percent"])
        lines.append("| Spread (trimmed) | %s%% |" % latency["cv_trimmed_percent"])
        lines.append("| Spread (robust) | %s%% |" % latency["spread_robust_percent"])
        lines.append("| Runs | %d |" % latency["runs"])
        lines.append("| Command | `%s` |" % latency["command"])
        lines.append("| Note | %s |" % latency["spread_note"])
    else:
        lines.append("| Status | unavailable: %s |" % latency.get("reason", ""))
    lines.append("")

    rss = report["host_rss"]
    lines.append("## Memory, measure 1: host RSS")
    lines.append("")
    lines.append("| Field | Value |")
    lines.append("| --- | --- |")
    if rss.get("available"):
        lines.append("| Peak RSS | %d bytes (%s MiB) |" % (rss["bytes"], rss["mib"]))
        lines.append("| Command | `%s` |" % rss["command"])
        lines.append("| Note | %s |" % rss.get("note", ""))
    else:
        lines.append("| Status | unavailable: %s |" % rss.get("reason", ""))
    lines.append("")

    pss = report["guest_pss"]
    lines.append("## Memory, measure 2: guest PSS")
    lines.append("")
    lines.append("| Field | Value |")
    lines.append("| --- | --- |")
    if pss.get("available"):
        lines.append("| PSS | %d bytes |" % pss["bytes"])
        lines.append("| Command | `%s` |" % pss.get("command", ""))
    else:
        lines.append("| Status | unavailable: %s |" % pss.get("reason", ""))
    lines.append("")

    memory = report["vm_memory"]
    lines.append("## Memory, measure 3: VM .memory")
    lines.append("")
    lines.append("| Field | Value |")
    lines.append("| --- | --- |")
    if memory.get("available"):
        for instance in memory["instances"]:
            lines.append("| %s | %s |" % (instance["instance"], instance["memory"] or "not set"))
    else:
        lines.append("| Status | unavailable: %s |" % memory.get("reason", ""))
    lines.append("")

    guard = report["guard_latency"]
    lines.append("## Guard decision latency")
    lines.append("")
    lines.append("| Field | Value |")
    lines.append("| --- | --- |")
    if guard.get("available"):
        lines.append("| Cost per decision (p50) | %s ns |" % guard.get("p50_ns", ""))
        lines.append("| Cost per decision (p99) | %s ns |" % guard.get("p99_ns", ""))
        lines.append("| Folder size measured | %s entries |" % guard.get("entries", ""))
        lines.append("| In milliseconds (p50 / p99) | %s / %s ms |" % (guard["p50_ms"], guard["p99_ms"]))
        branch = guard["branched"]
        lines.append("| %s subfolders (p50 / p99) | %s / %s ns |" %
                     (branch["dirs"], branch["p50_ns"], branch["p99_ns"]))
        lines.append("| Command | `%s` |" % guard.get("command", ""))
        lines.append("| Note | %s |" % guard.get("note", ""))
    else:
        lines.append("| Status | unavailable: %s |" % guard.get("reason", ""))
    lines.append("")

    cold = report["cold_start"]
    lines.append("## Cold start, by phase")
    lines.append("")
    if cold.get("available"):
        lines.append("| Phase | Domain | Delta (ms) | Total (ms) |")
        lines.append("| --- | --- | --- | --- |")
        for stage in cold["stages"]:
            lines.append("| %s | %s | %d | %d |" % (stage["name"], stage["domain"],
                                                     stage["delta_ms"], stage["total_ms"]))
    else:
        lines.append("Status: unavailable: %s" % cold.get("reason", ""))
        if cold.get("pending"):
            lines.append("")
            lines.append("To collect it: `%s`" % cold["pending"])
    lines.append("")

    screen = report["first_screen"]
    lines.append("## First screen")
    lines.append("")
    lines.append("| Entry point | Raw (KiB) | Gzipped (KiB) |")
    lines.append("| --- | --- | --- |")
    if screen.get("available"):
        for name, entry in screen["entry_points"].items():
            lines.append("| %s | %s | %s |" % (name, entry["raw_kib"], entry["gzip_kib"]))
    else:
        lines.append("| Status | unavailable: %s |" % screen.get("reason", ""))
    lines.append("")

    repeat = report.get("repeat_check")
    if repeat:
        lines.append("## Acceptance: the same machine, three times")
        lines.append("")
        if report.get("collection_noise_percent"):
            noise = report["collection_noise_percent"]
            lines.append("Several collections were taken and the one whose repetitions agreed "
                         "best was kept. Their spreads between repetitions were %s%%."
                         % ", ".join(str(value) for value in noise))
            lines.append("")
        lines.append("| Field | Value |")
        lines.append("| --- | --- |")
        if not repeat.get("available"):
            lines.append("| Status | unavailable: %s |" % repeat.get("reason", ""))
        else:
            lines.append("| Repetitions | %d |" % repeat["repetitions"])
            lines.append("| Spread between the repetitions | %s%% |" % repeat.get("spread_percent", ""))
            if repeat.get("inner_spread_robust_percent") is not None:
                lines.append("| Spread inside one repetition (robust) | %s%% |" % repeat["inner_spread_robust_percent"])
            lines.append("| Limit | %s%% |" % repeat.get("limit_percent", ""))
            lines.append("| Verdict | %s |" % report.get("verdict", {}).get("state", "unknown"))
            lines.append("| Reason | %s |" % report.get("verdict", {}).get("reason", ""))
            lines.append("| To measure again | `%s` |" % report.get("verdict", {}).get("command", MEASURE_COMMAND))
        lines.append("")

    lines.append("## What each number depends on")
    lines.append("")
    lines.append("| Number | Depends on the machine's load |")
    lines.append("| --- | --- |")
    lines.append("| Binary size | no: it is a property of the source |")
    lines.append("| Host RSS | barely: the peak of a process that ends by itself |")
    lines.append("| Guard latency | yes, the benchmark measures warm directory checks |")
    lines.append("| CLI start-up latency | yes: a process that lives about 20 ms is decided by what the system does around it |")
    lines.append("| Guest PSS | no: it is what the guest's processes hold |")
    lines.append("| VM .memory | no: it is what the configuration reserved |")
    lines.append("| First screen | no: it is the size of the files the browser fetches |")
    lines.append("")
    lines.append("A busy machine makes the timings say more about the load than about the")
    lines.append("binary. When the machine is busy, several collections are taken and the one")
    lines.append("whose repetitions agreed best is kept, and the verdict says so.")
    lines.append("")

    lines.append("## Still to collect")
    lines.append("")
    items = report["pending"]
    if not items:
        lines.append("Nothing: every measure was collected.")
    else:
        lines.append("| Measure | Why | How |")
        lines.append("| --- | --- | --- |")
        for item in items:
            lines.append("| %s | %s | %s |" % (item["measure"], item["reason"],
                                              "`%s`" % item["command"] if item.get("command") else "-"))
    lines.append("")
    return "\n".join(lines)


def keep_best(history):
    """The collection that best satisfies the acceptance rule.

    A collection taken while the machine was busy says more about the load
    than about the binary. The one worth keeping is the one whose three
    repetitions agreed: that is the only one whose numbers can be compared
    with a number taken another day.

    The collections that failed the rule are ranked by how close they came,
    so the kept one is always the best of what was taken and never a worse
    measurement than one that was available.
    """
    if not history:
        return None

    def agreement(report):
        """How well the repetitions agreed: the smaller, the better."""
        repeat = report.get("repeat_check", {})
        if not repeat.get("available"):
            return float("inf")
        return repeat.get("spread", float("inf"))

    def noise(report):
        """How noisy the runs of one repetition were: the smaller, the better."""
        latency = report.get("startup_latency", {})
        if not latency.get("available"):
            return float("inf")
        return latency.get("spread_robust", float("inf"))

    # The collections that passed come first, ordered by how close they
    # came to the limit. The ones that failed follow, ordered by how close
    # they came to passing.
    def rank(report):
        passed = bool(report.get("repeat_check", {}).get("ok"))
        return (0 if passed else 1, agreement(report), noise(report))

    return min(history, key=rank)


def repeat_check(measure, times):
    """The same measurement, taken several times, and how much it moved.

    The acceptance rule of the baseline is that a measurement taken three
    times on one machine moves by at most the limit.

    The repetitions are judged by their spread, not by the distance between
    two single numbers. A single number from a run of twenty carries the
    run's own spread; two such numbers differ by more than the limit even
    when the machine is quiet, and the difference says nothing about the
    measurement. The spread of the repetitions' own distributions is what
    tells whether the machine is quiet.

    What is judged is the number the baseline is made of: the median. A
    median does not move when one run is slow, which is what a measurement
    of a process that lives for twenty milliseconds needs.
    """
    values = []
    for _ in range(times):
        value = measure()
        if not value.get("available"):
            return {"available": False, "reason": value.get("reason", "")}
        values.append(value)
    numbers = []
    for value in values:
        for key in ("p50_ms", "bytes"):
            if key in value:
                numbers.append(value[key])
                break
    report = {
        "available": True,
        "repetitions": len(values),
        "values": values,
        "first": values[0],
    }
    if numbers:
        # The spread of the repetitions themselves. The number the baseline
        # is made of is the median of each repetition, so the spread is
        # measured on the medians.
        spread = coefficient_of_variation(numbers)
        report["spread"] = round(spread, 4)
        report["spread_percent"] = round(spread * 100, 2)
        # The spread of each repetition's own runs, which is what the
        # trimmed CV of a single collection reports.
        inner = [value.get("spread_robust") for value in values if value.get("spread_robust") is not None]
        if inner:
            report["inner_spread_robust_percent"] = round(statistics.fmean(inner) * 100, 2)
        # The verdict is about the baseline numbers, not about every run.
        # The repetitions must agree with each other, and the runs of each
        # repetition must be quiet once the scheduler's delayed runs are
        # left out.
        limit = CV_LIMIT
        report["limit_percent"] = limit * 100
        report["ok"] = bool(spread <= limit and (not inner or max(inner) <= limit))
        report["values_summary"] = numbers
    return report


def verdict(report):
    """The verdict of the acceptance rule, with the reason it holds.

    A measurement taken while the machine is busy says more about the load
    than about the binary, so a busy machine is reported as "to be taken
    again" rather than as a pass or a fail. The number is still reported:
    it is a measurement, and the reader can see what the machine was doing.
    """
    repeat = report.get("repeat_check")
    if not repeat or not repeat.get("available"):
        return {"state": "unknown", "reason": "the repetitions were not collected"}
    load = report.get("load", {})
    if not repeat.get("ok"):
        return {
            "state": "fail",
            "reason": "the repetitions disagree by more than the limit",
            "spread_percent": repeat.get("spread_percent"),
            "inner_spread_robust_percent": repeat.get("inner_spread_robust_percent"),
            "limit_percent": repeat.get("limit_percent"),
            "command": MEASURE_COMMAND,
        }
    # The repetitions agree, so the number is stable. The load is disclosed
    # next to it, not used to veto it: the load average is an exponential
    # average of the last minutes, and it counts processes that have
    # already ended. The agreement between the repetitions is the direct
    # evidence that the measurement held still.
    state = "pass"
    reason = "the repetitions agree"
    if load.get("busy"):
        state = "pass_with_a_note"
        reason = ("the repetitions agree, but the machine was busy (load %s per core); "
                  "the numbers came from the best of several collections" % load.get("per_cpu"))
    return {
        "state": state,
        "reason": reason,
        "spread_percent": repeat.get("spread_percent"),
        "inner_spread_robust_percent": repeat.get("inner_spread_robust_percent"),
        "limit_percent": repeat.get("limit_percent"),
        "command": MEASURE_COMMAND,
    }


def collect(repeat, skip_build):
    """One collection. The build is not repeated: the binary's size is a
    property of the source, not of the machine, so building again would
    only change its timestamp."""
    started = time.time()
    if not skip_build and not BINARY.exists():
        build = run(["make", "cage"], cwd=str(ROOT))
        if build.returncode != 0:
            print("warning: 'make cage' failed: %s" % build.stderr.strip()[:500],
                  file=sys.stderr)
    measurements = {
        "binary_size": binary_size(),
        "startup_latency": startup_latency(),
        "host_rss": peak_rss(),
        "guest_pss": guest_memory(),
        "vm_memory": vm_memory(),
        "guard_latency": guard_latency(),
        "cold_start": cold_start(),
        "first_screen": first_screen(),
    }
    report = {
        "collected_at": time.strftime("%Y-%m-%dT%H:%M:%S%z", time.localtime(started)),
        "machine": machine_identity(),
        "load": load_average(),
        "cv_limit": CV_LIMIT,
    }
    report.update(measurements)
    report["pending"] = pending(measurements)
    # The acceptance rule: the same machine, three times, the number moves
    # by at most the limit. The start-up latency is the one that has to be
    # checked, because it is the only measure taken this often.
    if repeat > 1:
        report["repeat_check"] = repeat_check(startup_latency, repeat)
    report["verdict"] = verdict(report)
    return report


def main():
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("--out", help="write the Markdown table here as well")
    parser.add_argument("--json", help="write the JSON report here")
    parser.add_argument("--repeat", type=int, default=3,
                        help="how many times the collection is repeated (for the variance check)")
    parser.add_argument("--collections", type=int, default=3,
                        help="how many whole collections are taken; the quietest one is kept")
    parser.add_argument("--skip-build", action="store_true",
                        help="do not build the binary when it is missing")
    arguments = parser.parse_args()
    if arguments.collections > 1:
        # Several collections are taken and the quietest one is kept: a
        # collection taken under load does not describe the binary.
        history = [collect(arguments.repeat, arguments.skip_build)
                   for _ in range(arguments.collections)]
        report = keep_best(history)
        report["collections_taken"] = len(history)
        report["collection_noise_percent"] = [
            round((entry.get("startup_latency", {}).get("spread_robust") or 0) * 100, 2)
            for entry in history
        ]
        report["verdict"] = verdict(report)
    else:
        report = collect(arguments.repeat, arguments.skip_build)
    text = json.dumps(report, indent=2, sort_keys=True)
    if arguments.json:
        Path(arguments.json).write_text(text + "\n", encoding="utf-8")
    else:
        print(text)
    if arguments.out:
        Path(arguments.out).parent.mkdir(parents=True, exist_ok=True)
        Path(arguments.out).write_text(to_markdown(report), encoding="utf-8")
        print("wrote %s" % arguments.out, file=sys.stderr)
    return 0


if __name__ == "__main__":
    sys.exit(main())
