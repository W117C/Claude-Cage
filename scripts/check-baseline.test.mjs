import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { checkBaseline } from "./check-baseline.mjs";

// The table the repository carries must pass the check.
test("the committed baseline table passes its own check", () => {
  const text = readFileSync(new URL("../docs/baseline.md", import.meta.url), "utf8");
  const failures = checkBaseline(text);
  assert.deepEqual(failures, [], `the committed table failed: ${failures.join("; ")}`);
});

const GOOD = `# Claude Cage baseline

| Field | Value |
| --- | --- |
| Collected at | 2026-12-26T20:00:00+0800 |
| Machine | host |
| OS | macOS |
| CPU | arm |
| Build | \`make cage\` |

## Binary size (release)

| Field | Value |
| --- | --- |
| Bytes | 1 |
| Command | \`make cage\` |

## CLI start-up latency

| Field | Value |
| --- | --- |
| p50 | 1 ms |
| Command | \`hyperfine\` |

## Memory, measure 1: host RSS

| Field | Value |
| --- | --- |
| Peak RSS | 1 |
| Command | \`/usr/bin/time -l\` |

## Memory, measure 2: guest PSS

| Field | Value |
| --- | --- |
| Status | unavailable: needs a running guest |

## Memory, measure 3: VM .memory

| Field | Value |
| --- | --- |
| Status | unavailable |

## Guard decision latency

| Field | Value |
| --- | --- |
| Cost per decision | 1 ns |

## Cold start, by phase

Status: unavailable

## First screen

| Entry point | Raw (KiB) | Gzipped (KiB) |
| --- | --- | --- |
| desktop | 1 | 1 |

## What each number depends on

| Number | Depends on the machine's load |
| --- | --- |
| Binary size | no |

## Acceptance: the same machine, three times

| Field | Value |
| --- | --- |
| Repetitions | 3 |
| Spread between the repetitions | 1% |
| Limit | 5% |
| Verdict | pass |
| Reason | because |
`;

test("a complete table passes", () => {
  assert.deepEqual(checkBaseline(GOOD), []);
});

test("a missing section is reported", () => {
  const text = GOOD.replace("## Guard decision latency", "## Something else");
  const failures = checkBaseline(text);
  assert.ok(failures.some((failure) => failure.includes("Guard decision latency")));
});

test("a missing field is reported", () => {
  const text = GOOD.replace("| Machine | host |\n", "");
  const failures = checkBaseline(text);
  assert.ok(failures.some((failure) => failure.includes("Machine")));
});

test("a measured section without a command is reported", () => {
  const text = GOOD.replace("| Command | `make cage` |", "| Bytes | 1 |");
  const failures = checkBaseline(text);
  assert.ok(failures.some((failure) => failure.includes("command")));
});

test("a table without the load disclosure is reported", () => {
  const text = GOOD.replace("## What each number depends on", "## Notes");
  const failures = checkBaseline(text);
  assert.ok(failures.some((failure) => failure.includes("load")));
});

test("a verdict without a reason is reported", () => {
  const text = GOOD.replace("| Reason | because |\n", "");
  const failures = checkBaseline(text);
  assert.ok(failures.some((failure) => failure.includes("reason")));
});

test("a table without the acceptance section is reported", () => {
  const text = GOOD.replace("## Acceptance: the same machine, three times", "## Notes");
  const failures = checkBaseline(text);
  assert.ok(failures.some((failure) => failure.includes("acceptance")));
});

test("a pass without the spread behind it is reported", () => {
  const text = GOOD.replace("| Spread between the repetitions | 1% |\n", "");
  const failures = checkBaseline(text);
  assert.ok(failures.some((failure) => failure.includes("pass")));
});

test("a table that mixes the memory measures is reported", () => {
  const text = GOOD.replace("## Memory, measure 2: guest PSS", "## Memory, measure 2").replace("guest PSS", "host RSS");
  const failures = checkBaseline(text);
  assert.ok(failures.some((failure) => failure.includes("guest PSS")));
});
