#!/usr/bin/env python3
"""What the environment costs while it is observed, as JSON.

    bench-guest-probe.py [--seconds N]
    cage run python3 - --seconds N < scripts/bench-guest-probe.py   (from the host)

Runs inside the Debian environment and only reads /proc and socket counters:
memory, the CPU each kind of process used during the window, and for every
display server its size, its CPU and what it sent to viewers. Nothing is
started, stopped or drawn; what the numbers mean depends on what the
workbench was doing meanwhile (left alone, scrolling a page, ...), which the
caller records. Standard library only.

The report carries the guest's memory in two forms, and they are not the
same number:

  pss_bytes - the proportional set size, read from each process's
    smaps_rollup. A page shared with another process is divided between the
    processes that hold it, so the sum over the processes counts every page
    once. This is what the guest costs, and it is the number to report.
  resident_bytes - the resident sizes added up. A shared page is counted
    once per process, so this sum counts it many times. It is only good for
    comparing two snapshots of the same guest, never as the guest's cost.

The "processes" list names every process the probe saw, with what it costs,
so a number in the summary can be traced back to the process behind it.
"""
import argparse
import json
import os
import re
import subprocess
import time

TICKS = os.sysconf("SC_CLK_TCK")
PAGE = os.sysconf("SC_PAGE_SIZE")

# First match wins; the rest of the environment is "other".
KINDS = (
    ("display server", re.compile(r"(^|/)X(0)?tigervnc( |$)")),
    ("browser", re.compile(r"(^|/)chrom(e|ium)\b")),
    ("claude desktop", re.compile(r"claude-desktop")),
    ("editor", re.compile(r"code-server")),
    ("claude code", re.compile(r"(^|/)claude( |$)")),
)


def classify(command):
    for kind, pattern in KINDS:
        if pattern.search(command):
            return kind
    return "other"


def parse_stat(text):
    """CPU ticks (user + system) of a /proc/PID/stat line; comm may hold spaces."""
    fields = text[text.rindex(")") + 2:].split()
    return int(fields[11]) + int(fields[12])


def parse_display(command):
    """The display, size and viewer endpoint of an Xtigervnc command line."""
    args = command.split()
    option = lambda name: args[args.index(name) + 1] if name in args[:-1] else None
    display = next((arg for arg in args[1:] if re.fullmatch(r":\d+", arg)), None)
    port = option("-rfbport")
    return {
        "display": display,
        "geometry": option("-geometry"),
        "tcp_port": int(port) if port and port.isdigit() and int(port) > 0 else None,
    }


def parse_sent(text):
    """Connections and bytes sent, from `ss -tinH` for one listening port."""
    sent = [int(value) for value in re.findall(r"\bbytes_sent:(\d+)", text)]
    return len(sent), sum(sent)


def parse_rollup(text):
    """The sizes in a smaps_rollup file, in bytes.

    The kernel reports the pages of a process grouped by kind. Pss is the
    share of those pages that this process owns: a page shared with another
    process is divided between them, so summing Pss over the processes
    counts every page once. Rss counts such a page once per process, so
    summing Rss over the processes counts it many times: Rss is only good
    for comparing one snapshot with another, never as a total.
    """
    values = {}
    for line in text.splitlines():
        name, _, rest = line.partition(":")
        fields = rest.split()
        if not fields:
            continue
        try:
            values[name.strip()] = int(fields[0]) * 1024
        except ValueError:
            continue
    return values


def rollup(pid):
    """The smaps_rollup of one process, or None when it cannot be read."""
    try:
        with open(f"/proc/{pid}/smaps_rollup") as file:
            return parse_rollup(file.read())
    except (FileNotFoundError, ProcessLookupError, PermissionError, OSError):
        return None


def processes():
    found = {}
    for entry in os.listdir("/proc"):
        if not entry.isdigit():
            continue
        try:
            with open(f"/proc/{entry}/cmdline", "rb") as file:
                command = file.read().replace(b"\0", b" ").decode(errors="replace").strip()
            if not command:
                continue  # kernel thread
            with open(f"/proc/{entry}/stat") as file:
                ticks = parse_stat(file.read())
            with open(f"/proc/{entry}/statm") as file:
                resident = int(file.read().split()[1]) * PAGE
        except (FileNotFoundError, ProcessLookupError, PermissionError):
            continue
        sizes = rollup(entry)
        found[int(entry)] = {
            "command": command,
            "ticks": ticks,
            "resident": resident,
            # Pss counts a shared page once across the processes that hold
            # it, so the sum over the processes is what the guest costs.
            "pss": sizes.get("Pss", 0) if sizes else 0,
            # Private_Clean and Private_Dirty are pages no other process
            # shares: they are what this process alone costs.
            "private": (sizes.get("Private_Clean", 0) + sizes.get("Private_Dirty", 0)) if sizes else 0,
            "swap": sizes.get("Swap", 0) if sizes else 0,
            "rollup": sizes is not None,
        }
    return found


def busy_ticks():
    with open("/proc/stat") as file:
        values = [int(value) for value in file.readline().split()[1:]]
    return sum(values) - values[3] - values[4]  # all but idle and iowait


def memory():
    values = {}
    with open("/proc/meminfo") as file:
        for line in file:
            name, value = line.split(":")
            values[name] = int(value.split()[0]) * 1024
    return {
        "total_bytes": values["MemTotal"],
        "available_bytes": values["MemAvailable"],
        "swap_used_bytes": values["SwapTotal"] - values["SwapFree"],
    }


def sent(port):
    try:
        result = subprocess.run(["ss", "-tinH", f"sport = :{port}"], capture_output=True, text=True, timeout=5)
    except (OSError, subprocess.TimeoutExpired):
        return None
    return parse_sent(result.stdout) if result.returncode == 0 else None


def summarize(before, after, seconds):
    """Per-kind totals and per-display CPU from two process snapshots.

    The totals carry three sizes, and they are not interchangeable:

      resident_bytes - the resident sizes added up. A page shared between
        two processes is counted twice, so this is only good for comparing
        two snapshots of the same guest, never as the guest's cost.
      pss_bytes - the proportional set size added up. A shared page is
        divided between the processes that hold it, so this is what the
        guest costs and is the number to report.
      private_bytes - the pages no other process shares.
    """
    cores = lambda pid: max(0, after[pid]["ticks"] - before.get(pid, {"ticks": 0})["ticks"]) / TICKS / seconds
    kinds = {}
    displays = []
    for pid, process in after.items():
        kind = classify(process["command"])
        total = kinds.setdefault(kind, {
            "kind": kind,
            "processes": 0,
            "resident_bytes": 0,
            "pss_bytes": 0,
            "private_bytes": 0,
            "swap_bytes": 0,
            "cpu_cores": 0.0,
        })
        total["processes"] += 1
        total["resident_bytes"] += process["resident"]
        # A snapshot without the rollup sizes has none to add: the size is
        # unknown, not zero. The kinds carry a flag for that.
        total["pss_bytes"] += process.get("pss", 0)
        total["private_bytes"] += process.get("private", 0)
        total["swap_bytes"] += process.get("swap", 0)
        total["cpu_cores"] += cores(pid)
        if kind == "display server" and "Xtigervnc" in process["command"].split()[0]:
            displays.append({**parse_display(process["command"]), "cpu_cores": round(cores(pid), 3)})
    for total in kinds.values():
        total["cpu_cores"] = round(total["cpu_cores"], 3)
    # Ordered by what the kind costs: the PSS first, because it counts a
    # shared page once. The resident size breaks a tie, for a snapshot that
    # has no rollup sizes.
    ordered = sorted(kinds.values(), key=lambda total: (-total["pss_bytes"], -total["resident_bytes"]))
    return ordered, sorted(displays, key=lambda d: d["display"] or "")


def pid_map(after):
    """The processes of the guest, each with what it costs.

    The map names every process the probe saw, so a number in the summary
    can be traced back to the process that produced it. It is the answer to
    "which process is this", which a per-kind total alone cannot answer.
    """
    entries = []
    for pid, process in sorted(after.items()):
        entries.append({
            "pid": pid,
            "kind": classify(process["command"]),
            "command": process["command"][:200],
            "resident_bytes": process["resident"],
            "pss_bytes": process["pss"],
            "private_bytes": process["private"],
            "swap_bytes": process["swap"],
            "cpu_cores": round(max(0, process["ticks"]) / TICKS, 3),
        })
    return entries


def observe(seconds):
    before, busy, started = processes(), busy_ticks(), time.monotonic()
    ports = {parse_display(p["command"])["tcp_port"] for p in before.values() if classify(p["command"]) == "display server"} - {None}
    sent_before = {port: sent(port) for port in ports}
    time.sleep(seconds)
    elapsed = time.monotonic() - started
    after = processes()
    kinds, displays = summarize(before, after, elapsed)
    for display in displays:
        port = display.pop("tcp_port")
        first, last = sent_before.get(port), sent(port) if port else None
        # Unix-socket displays have no per-connection counters to read.
        display["viewers"] = last[0] if last else None
        display["sent_bytes_per_second"] = round(max(0, last[1] - first[1]) / elapsed) if first and last else None
    pss_total = sum(kind["pss_bytes"] for kind in kinds)
    resident_total = sum(kind["resident_bytes"] for kind in kinds)
    return {
        "seconds": round(elapsed, 1),
        "cpus": os.cpu_count(),
        "busy_cores": round((busy_ticks() - busy) / TICKS / elapsed, 3),
        "memory": memory(),
        # The three sizes, never mixed. pss_bytes is the one to report: it
        # counts a shared page once. resident_bytes is what a sum of RSS
        # gives, and it counts a shared page once per process.
        "memory_measures": {
            "pss_bytes": pss_total,
            "resident_bytes_summed": resident_total,
            "resident_note": "a shared page is counted once per process; use it only to compare two snapshots",
            "pss_note": "a shared page is divided between the processes that hold it; this is the guest's cost",
        },
        "kinds": kinds,
        "displays": displays,
        # Every process the probe saw, with what it costs.
        "processes": pid_map(after),
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("--seconds", type=float, default=30)
    arguments = parser.parse_args()
    print(json.dumps(observe(max(1.0, arguments.seconds)), indent=2))
