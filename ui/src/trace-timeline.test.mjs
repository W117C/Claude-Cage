import assert from "node:assert/strict";
import test from "node:test";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { pathToFileURL } from "node:url";
import { transformWithOxc } from "vite";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";

const require = createRequire(import.meta.url);
const reactURL = pathToFileURL(require.resolve("react")).href;

// Load JSX component through Vite's Oxc transform so node:test can render it directly.
async function loadTraceTimelineModule() {
  const source = readFileSync(new URL("./trace-timeline.jsx", import.meta.url), "utf8");
  const patched = source
    .replace('import React, { useEffect, useState } from "react";', `import React from ${JSON.stringify(reactURL)};\nconst { useEffect, useState } = React;`);
  const transformed = await transformWithOxc(patched, "trace-timeline.jsx", {
    lang: "jsx",
    jsx: { runtime: "classic" },
  });
  const encoded = Buffer.from(transformed.code, "utf8").toString("base64");
  return import(`data:text/javascript;base64,${encoded}`);
}

test("buildTimelineModel covers empty, in-progress, completed, failed and child filtering states", async () => {
  const { buildTimelineModel } = await loadTraceTimelineModule();

  assert.equal(buildTimelineModel(null), null);
  assert.equal(buildTimelineModel({ task: "task_start", segments: [] }), null);

  const running = buildTimelineModel({
    task: "task_start",
    total_ms: 13600,
    segments: [{ key: "vm_to_ready", label: "VM 启动 → 就绪", ms: 13600, status: "ok" }],
  });
  assert.equal(running.isTerminal, false);
  assert.equal(running.outcomeText, "…");
  assert.equal(running.totalLabel, "总 13.6s");

  const completed = buildTimelineModel({
    task: "task_start",
    outcome: "completed",
    total_ms: 46800,
    segments: [
      { key: "vm_to_ready", label: "VM 启动 → 就绪", ms: 13600 },
      { key: "plugin_connect", label: "插件 connect", ms: 24700, status: "timeout", error: "plugin timeout" },
      { key: "finish", label: "收尾", ms: 4700, status: "unknown" },
    ],
    children: {
      vm_to_ready: [{ name: "ignored-child", ms: 100, status: "ok" }],
      plugin_connect: [
        { name: "browser", ms: 20085, status: "timeout", error: "context deadline exceeded" },
        { name: "cage-plugin", ms: 1200, status: "ok" },
      ],
    },
  });
  assert.equal(completed.isTerminal, true);
  assert.equal(completed.segments[0].status, "ok");
  assert.equal(completed.segments[2].status, "ok");
  assert.deepEqual(
    completed.segments.map(seg => seg.weight),
    [13600, 24700, 4700],
  );
  assert.deepEqual(
    completed.pluginChildren.map(child => child.name),
    ["browser", "cage-plugin"],
  );
  assert.deepEqual(completed.failedPluginNames, ["browser"]);

  const failed = buildTimelineModel({
    task: "task_start",
    outcome: "failed",
    total_ms: 18000,
    segments: [
      { key: "vm_to_ready", label: "VM 启动 → 就绪", ms: 13600, status: "ok" },
      { key: "plugin_connect", label: "插件 connect", ms: 4400, status: "failed", error: "connect failed" },
    ],
  });
  assert.equal(failed.totalLabel, "总 ≥18.0s");
  assert.equal(failed.outcomeText, "failed");
});

test("TraceTimeline renders proportional segments, accessible timeout cues, and hides empty state", async () => {
  const { default: TraceTimeline } = await loadTraceTimelineModule();

  assert.equal(renderToStaticMarkup(React.createElement(TraceTimeline, { initialTimeline: null })), "");
  assert.equal(renderToStaticMarkup(React.createElement(TraceTimeline, { initialTimeline: { segments: [] } })), "");

  const html = renderToStaticMarkup(
    React.createElement(TraceTimeline, {
      initialTimeline: {
        task: "task_start",
        outcome: "completed",
        total_ms: 46800,
        segments: [
          { key: "vm_to_ready", label: "VM 启动 → 就绪", ms: 13600, status: "ok" },
          { key: "plugin_connect", label: "插件 connect", ms: 24700, status: "timeout", error: "plugin connect timed out" },
          { key: "finish", label: "收尾", ms: 4700, status: "ok" },
        ],
        children: {
          plugin_connect: [
            { name: "browser", ms: 20085, status: "timeout", error: "context deadline exceeded" },
            { name: "cage-plugin", ms: 1200, status: "ok" },
          ],
        },
      },
    }),
  );

  assert.match(html, /总 46\.8s/);
  assert.match(html, /flex:13600 1 0%/);
  assert.match(html, /flex:24700 1 0%/);
  assert.match(html, /flex:4700 1 0%/);
  assert.match(html, /data-status="timeout"/);
  assert.match(html, />!</);
  assert.match(html, />timeout</);
  assert.match(html, /title="context deadline exceeded"/);
  // Healthy child stays collapsed by default; failed child is expanded automatically.
  assert.match(html, /trace-plugin-child-browser/);
  assert.doesNotMatch(html, /trace-plugin-child-cage-plugin/);
});
