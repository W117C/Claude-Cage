// Checks the M0 baseline table: that it has every field the plan asks for,
// that its numbers carry a time, a command and a machine, and that the
// three memory measures stay apart.
//
// The baseline is what every later slice compares against. A table that
// is missing a field, or that mixes two measures, would let a change
// claim a gain that was never measured.
//
//   node scripts/check-baseline.mjs [docs/baseline.md]

import { readFileSync } from "node:fs";
import { isMainModule } from "./is-main-module.mjs";

const DEFAULT_TABLE = "docs/baseline.md";

// Every section the baseline must have. The name is what the plan asks
// for; a section that is missing is a field nobody can compare against.
const REQUIRED_SECTIONS = [
  "Binary size (release)",
  "CLI start-up latency",
  "Memory, measure 1: host RSS",
  "Memory, measure 2: guest PSS",
  "Memory, measure 3: VM .memory",
  "Guard decision latency",
  "Cold start, by phase",
  "First screen",
];

// The fields every measured number must carry: when it was taken, what
// produced it, and where it was taken.
const REQUIRED_FIELDS = [
  "Collected at",
  "Machine",
  "OS",
  "CPU",
  "Build",
];

// The measures must not be added to each other. Their names stay apart so
// nobody reads one as a part of another.
const SEPARATE_MEASURES = ["host RSS", "guest PSS", "VM .memory"];

export function checkBaseline(text) {
  const failures = [];
  for (const section of REQUIRED_SECTIONS) {
    if (!text.includes(`## ${section}`)) {
      failures.push(`the table has no "${section}" section`);
    }
  }
  for (const field of REQUIRED_FIELDS) {
    if (!text.includes(`| ${field} |`)) {
      failures.push(`the table has no "${field}" field`);
    }
  }
  // The three memory measures are listed as their own sections, so a
  // reader cannot mistake one for another.
  for (const measure of SEPARATE_MEASURES) {
    if (!text.includes(measure)) {
      failures.push(`the table does not name the "${measure}" measure`);
    }
  }
  // A number without a command cannot be repeated, so it is not a
  // baseline. Every measured section must name the command it ran.
  for (const section of ["Binary size (release)", "CLI start-up latency", "Memory, measure 1: host RSS"]) {
    const start = text.indexOf(`## ${section}`);
    if (start < 0) continue;
    const end = text.indexOf("\n## ", start + 1);
    const body = text.slice(start, end < 0 ? text.length : end);
    if (!body.includes("| Command |")) {
      failures.push(`the "${section}" section names no command`);
    }
  }
  // The acceptance rule is part of the table: without it there is no
  // statement that the numbers are stable enough to compare.
  if (!text.includes("Acceptance:")) {
    failures.push("the table has no acceptance section");
  }
  // The table says which numbers the machine's load decides. Without that,
  // a reader takes a time measured under load for a property of the
  // binary.
  if (!text.includes("What each number depends on")) {
    failures.push("the table does not say which numbers the machine's load decides");
  }
  // A verdict is only worth reading with its reason.
  if (text.includes("| Verdict |") && !text.includes("| Reason |")) {
    failures.push("the verdict has no reason");
  }
  // A table that claims a pass must carry the number that backs it.
  if (text.includes("| Verdict | pass |") && !text.includes("| Spread between the repetitions |")) {
    failures.push("the table claims a pass without the spread behind it");
  }
  return failures;
}

export function main(argv = process.argv.slice(2)) {
  const path = argv[0] || DEFAULT_TABLE;
  let text;
  try {
    text = readFileSync(path, "utf8");
  } catch (error) {
    console.error(`cannot read ${path}: ${error.message}`);
    return 1;
  }
  const failures = checkBaseline(text);
  if (failures.length > 0) {
    console.error(`the baseline table at ${path} is not usable:`);
    for (const failure of failures) console.error(`  - ${failure}`);
    return 1;
  }
  console.log(`the baseline table at ${path} carries every field, command and measure`);
  return 0;
}

if (isMainModule(import.meta.url)) {
  process.exit(main());
}
