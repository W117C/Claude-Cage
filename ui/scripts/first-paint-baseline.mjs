// First paint baseline for the workbench.
//
// The bytes here are the ones a browser actually pulls while the page
// reaches its first screen, not the size of the build directory: every
// entry is a request the browser made, with the body size the browser
// received. The favicon is part of that set because the browser asks for
// it during the first paint, and on the phone build it used to be the
// largest single transfer.
//
// Metrics per surface:
//   bytes.raw        transferred bytes, as the server sent them
//   bytes.gzip       the same set compressed, for a server that encodes
//   paint            first contentful paint and largest contentful paint
//   interactive      load, dom content loaded and a quiet-window TTI
//   heap             JS heap used and total, from CDP Performance.getMetrics
//   renders          React commits, counted through the DevTools hook
//
// Run it against a built bundle:
//   node scripts/first-paint-baseline.mjs [--out <dir>]
// The optional --out writes the raw metrics as JSON next to the summary.
import { createServer } from "node:http";
import { readFile, writeFile, mkdir } from "node:fs/promises";
import { existsSync } from "node:fs";
import { gzipSync } from "node:zlib";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const here = path.dirname(fileURLToPath(import.meta.url));
const uiRoot = path.resolve(here, "..");
const buildRoot = path.resolve(uiRoot, "../internal/desktopclient/web");

const MIME = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".png": "image/png",
  ".svg": "image/svg+xml",
  ".json": "application/json",
  ".woff2": "font/woff2",
};

export const surfaces = [
  {
    id: "desktop",
    entry: "/index.html",
    viewport: { width: 1280, height: 850 },
    deviceScaleFactor: 2,
    isMobile: false,
  },
  {
    id: "mobile",
    entry: "/mobile.html",
    viewport: { width: 390, height: 844 },
    deviceScaleFactor: 3,
    isMobile: true,
    hasTouch: true,
  },
];

// A quiet window of five seconds without a long task is the usual TTI
// approximation; Chrome has no direct TTI signal any more.
const QUIET_WINDOW_MS = 5000;

function browserLaunchOptions() {
  const executablePath =
    process.env.CAGE_TEST_BROWSER_PATH ||
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
  return { headless: true, ...(existsSync(executablePath) ? { executablePath } : {}) };
}

async function loadPlaywright() {
  for (const name of [process.env.CAGE_PLAYWRIGHT_MODULE, "playwright", "playwright-core"]) {
    if (!name) continue;
    try {
      return require(name);
    } catch {}
  }
  throw new Error(
    "No Playwright installation found. Install playwright or playwright-core, or set CAGE_PLAYWRIGHT_MODULE.",
  );
}

// The production bundle is served as it ships: no compression, so the
// numbers match what a user downloads today.
async function startStaticServer(root) {
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, "http://127.0.0.1");
    let file = decodeURIComponent(url.pathname);
    if (file.endsWith("/")) file += "index.html";
    const target = path.join(root, path.normalize(file));
    if (!target.startsWith(root)) {
      response.writeHead(403).end();
      return;
    }
    try {
      const body = await readFile(target);
      response.writeHead(200, {
        "content-type": MIME[path.extname(target)] || "application/octet-stream",
        "content-length": body.length,
        "cache-control": "no-store",
      });
      response.end(body);
    } catch {
      response.writeHead(404).end("not found");
    }
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  return { server, origin: `http://127.0.0.1:${server.address().port}` };
}

const installObservers = () => {
  window.__cageBaseline = { lcp: 0, paint: {}, longTasks: [], commits: 0, unmounts: 0 };
  try {
    new PerformanceObserver((list) => {
      for (const entry of list.getEntries()) window.__cageBaseline.lcp = entry.startTime;
    }).observe({ type: "largest-contentful-paint", buffered: true });
  } catch {}
  try {
    new PerformanceObserver((list) => {
      for (const entry of list.getEntries()) window.__cageBaseline.paint[entry.name] = entry.startTime;
    }).observe({ type: "paint", buffered: true });
  } catch {}
  try {
    new PerformanceObserver((list) => {
      for (const entry of list.getEntries()) {
        window.__cageBaseline.longTasks.push({ start: entry.startTime, duration: entry.duration });
      }
    }).observe({ type: "longtask", buffered: true });
  } catch {}
  // React commits its work through the DevTools hook when one is present.
  // The production bundle still looks for it, so a counting hook measures
  // renders without changing what the page does.
  const hook = {
    isDisabled: false,
    supportsFiber: true,
    supportsFlight: true,
    checkDCE: () => {},
    renderers: new Map(),
    inject(internals) {
      const id = hook.renderers.size + 1;
      hook.renderers.set(id, internals);
      return id;
    },
    onCommitFiberRoot() {
      window.__cageBaseline.commits += 1;
    },
    onCommitFiberUnmount() {
      window.__cageBaseline.unmounts += 1;
    },
    onPostCommitFiberRoot() {},
  };
  window.__REACT_DEVTOOLS_GLOBAL_HOOK__ = hook;
};

async function measureSurface(playwright, origin, surface) {
  const browser = await playwright.chromium.launch(browserLaunchOptions());
  const context = await browser.newContext({
    viewport: surface.viewport,
    deviceScaleFactor: surface.deviceScaleFactor,
    isMobile: surface.isMobile,
    hasTouch: Boolean(surface.hasTouch),
  });
  await context.addInitScript(installObservers);
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));

  const client = await context.newCDPSession(page);
  await client.send("Network.enable");
  await client.send("Performance.enable");
  const requests = new Map();
  client.on("Network.requestWillBeSent", (event) => {
    requests.set(event.requestId, {
      url: event.request.url,
      type: event.type,
      startedAt: event.timestamp,
    });
  });
  client.on("Network.responseReceived", (event) => {
    const entry = requests.get(event.requestId);
    if (!entry) return;
    entry.status = event.response.status;
    entry.mimeType = event.response.mimeType;
    entry.fromCache = Boolean(event.response.fromDiskCache);
  });
  client.on("Network.loadingFinished", (event) => {
    const entry = requests.get(event.requestId);
    if (entry) entry.transferred = event.encodedDataLength;
  });

  const started = Date.now();
  await page.goto(origin + surface.entry, { waitUntil: "load" });
  // Let the first screen settle: the workbench polls its status, so the
  // quiet window is measured against a live page, not an idle one.
  await page.waitForTimeout(QUIET_WINDOW_MS + 2000);
  const wallMs = Date.now() - started;

  const observed = await page.evaluate(() => ({
    lcp: window.__cageBaseline.lcp,
    paint: window.__cageBaseline.paint,
    longTasks: window.__cageBaseline.longTasks,
    commits: window.__cageBaseline.commits,
    unmounts: window.__cageBaseline.unmounts,
    navigation: performance.getEntriesByType("navigation")[0]?.toJSON?.() || {},
  }));

  const metrics = await client.send("Performance.getMetrics");
  const byName = new Map(metrics.metrics.map((metric) => [metric.name, metric.value]));
  const heapUsed = byName.get("JSHeapUsedSize") || 0;
  const heapTotal = byName.get("JSHeapTotalSize") || 0;
  // The CDP Performance metrics use a monotonic clock in seconds, so the
  // paint timings come from the Navigation Timing entry, which is relative
  // to the navigation start and therefore readable as milliseconds.
  const domContentLoaded = observed.navigation.domContentLoadedEventEnd || 0;

  const transferred = [];
  for (const entry of requests.values()) {
    if (!entry.url.startsWith(origin)) continue;
    const body = await readFile(path.join(buildRoot, new URL(entry.url).pathname)).catch(() => null);
    transferred.push({
      url: entry.url.slice(origin.length),
      type: entry.type,
      status: entry.status || 0,
      transferred: entry.transferred || 0,
      raw: body ? body.length : entry.transferred || 0,
      gzip: body ? gzipSync(body, { level: 9 }).length : 0,
    });
  }
  transferred.sort((a, b) => b.raw - a.raw);

  // Quiet window: the first moment after the load with no long task.
  const lastLongTask = observed.longTasks.reduce(
    (max, task) => Math.max(max, task.start + task.duration),
    0,
  );
  const loadEnd = observed.navigation.loadEventEnd || 0;
  const interactive =
    Math.max(loadEnd, domContentLoaded, lastLongTask) + QUIET_WINDOW_MS;

  const rawTotal = transferred.reduce((sum, item) => sum + item.raw, 0);
  const gzipTotal = transferred.reduce((sum, item) => sum + item.gzip, 0);
  const wireTotal = transferred.reduce((sum, item) => sum + item.transferred, 0);

  await context.close();
  await browser.close();

  return {
    surface: surface.id,
    entry: surface.entry,
    viewport: surface.viewport,
    deviceScaleFactor: surface.deviceScaleFactor,
    bytes: {
      raw: rawTotal,
      gzip: gzipTotal,
      transferred: wireTotal,
      requests: transferred.length,
    },
    paint: {
      firstContentfulPaint: observed.paint["first-contentful-paint"] || 0,
      firstPaint: observed.paint["first-paint"] || 0,
      largestContentfulPaint: observed.lcp,
      domContentLoaded,
      loadEventEnd: loadEnd,
      interactive,
    },
    heap: {
      jsHeapUsedSize: heapUsed,
      jsHeapTotalSize: heapTotal,
      nodes: byName.get("Nodes") || 0,
      jsEventListeners: byName.get("JSEventListeners") || 0,
      layoutCount: byName.get("LayoutCount") || 0,
      recalcStyleCount: byName.get("RecalcStyleCount") || 0,
      scriptDuration: byName.get("ScriptDuration") || 0,
      taskDuration: byName.get("TaskDuration") || 0,
    },
    renders: {
      commits: observed.commits,
      unmounts: observed.unmounts,
    },
    longTasks: observed.longTasks,
    wallMs,
    errors,
    assets: transferred,
  };
}

const kib = (bytes) => (bytes / 1024).toFixed(1) + " KB";

export function formatSummary(results) {
  const lines = [];
  lines.push("First paint baseline");
  lines.push("");
  for (const result of results) {
    lines.push(
      `${result.surface} (${result.entry}, ${result.viewport.width}x${result.viewport.height} @${result.deviceScaleFactor}x)`,
    );
    lines.push(
      `  bytes    raw ${kib(result.bytes.raw)}  gzip ${kib(result.bytes.gzip)}  transferred ${kib(result.bytes.transferred)}  requests ${result.bytes.requests}`,
    );
    lines.push(
      `  paint    FCP ${result.paint.firstContentfulPaint.toFixed(0)}ms  LCP ${result.paint.largestContentfulPaint.toFixed(0)}ms  DCL ${result.paint.domContentLoaded.toFixed(0)}ms  load ${result.paint.loadEventEnd.toFixed(0)}ms  interactive ${result.paint.interactive.toFixed(0)}ms`,
    );
    lines.push(
      `  heap     used ${kib(result.heap.jsHeapUsedSize)}  total ${kib(result.heap.jsHeapTotalSize)}  nodes ${result.heap.nodes}  listeners ${result.heap.jsEventListeners}`,
    );
    lines.push(
      `  renders  commits ${result.renders.commits}  unmounts ${result.renders.unmounts}  long tasks ${result.longTasks.length}`,
    );
    lines.push("  largest transfers");
    for (const asset of result.assets.slice(0, 8)) {
      lines.push(
        `    ${kib(asset.raw).padStart(10)}  gzip ${kib(asset.gzip).padStart(10)}  ${asset.url}`,
      );
    }
    if (result.errors.length) lines.push(`  errors   ${result.errors.join(" | ")}`);
    lines.push("");
  }
  return lines.join("\n");
}

export async function collectBaseline({ origin } = {}) {
  if (!existsSync(buildRoot)) {
    throw new Error(`No built bundle at ${buildRoot}. Run "npm run build" in ui/ first.`);
  }
  const playwright = await loadPlaywright();
  const serving = origin ? null : await startStaticServer(buildRoot);
  const base = origin || serving.origin;
  const results = [];
  try {
    for (const surface of surfaces) {
      results.push(await measureSurface(playwright, base, surface));
    }
  } finally {
    if (serving) await new Promise((resolve) => serving.server.close(resolve));
  }
  return results;
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const outIndex = process.argv.indexOf("--out");
  const outDir = outIndex > -1 ? process.argv[outIndex + 1] : "";
  const originIndex = process.argv.indexOf("--origin");
  const origin = originIndex > -1 ? process.argv[originIndex + 1] : undefined;
  const results = await collectBaseline({ origin });
  process.stdout.write(formatSummary(results));
  if (outDir) {
    await mkdir(outDir, { recursive: true });
    const file = path.join(outDir, "first-paint-baseline.json");
    await writeFile(file, JSON.stringify(results, null, 2));
    process.stdout.write(`\nWrote ${file}\n`);
  }
}
