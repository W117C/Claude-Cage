// M0-c: reproducible first-load baseline for the built workbench assets.
// Measures raw and gzip-9 bytes of the real first-load resource set (favicon included),
// navigation/paint timings, an explicit TTI proxy, idle JS heap, and idle /status polling.
// No new dependencies: uses Playwright (or CAGE_PLAYWRIGHT_MODULE) + Node builtins.
// --static runs without a browser and measures the exact index.html script/link set.
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { readFile, writeFile } from "node:fs/promises";
import { existsSync, readFileSync } from "node:fs";
import { extname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";

const require = createRequire(import.meta.url);
const uiRoot = fileURLToPath(new URL("..", import.meta.url));
const webRoot = process.env.CAGE_WEB_ROOT || resolve(uiRoot, "../internal/desktopclient/web");
const outFile = process.env.CAGE_BASELINE_OUT || "";
const idleMs = Number(process.env.CAGE_IDLE_MS || 10000);
const engineName = process.env.CAGE_PLAYWRIGHT_MODULE || "playwright";
const defaultChrome = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const executablePath = process.env.CAGE_TEST_BROWSER_PATH || (existsSync(defaultChrome) ? defaultChrome : undefined);

const MIME = {
  ".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8", ".png": "image/png", ".svg": "image/svg+xml",
  ".json": "application/json; charset=utf-8", ".woff2": "font/woff2",
};

function startStaticServer(root) {
  return new Promise((resolveServer, reject) => {
    const server = createServer(async (req, res) => {
      try {
        const url = new URL(req.url, "http://127.0.0.1");
        const rel = decodeURIComponent(url.pathname).replace(/^\/+/, "") || "index.html";
        const path = resolve(root, rel);
        if (!path.startsWith(resolve(root))) { res.writeHead(403).end(); return; }
        const body = await readFile(path);
        res.writeHead(200, {
          "Content-Type": MIME[extname(path)] || "application/octet-stream",
          "Cache-Control": "no-store",
        });
        res.end(body);
      } catch {
        res.writeHead(404).end();
      }
    });
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => resolveServer(server));
  });
}

function staticFirstLoadReport() {
  const reports = {};
  for (const [name, entry] of [["desktop", "index.html"], ["mobile", "mobile.html"]]) {
    const html = readFileSync(resolve(webRoot, entry), "utf8");
    const paths = [...html.matchAll(/<(?:script|link)\b[^>]*\b(?:src|href)=["']([^"']+)["']/gi)]
      .map((m) => decodeURIComponent(new URL(m[1], "http://cage.local/" + entry).pathname).slice(1));
    const resources = paths.map((path) => {
      const body = readFileSync(resolve(webRoot, path));
      return { path, raw: body.length, gzip: gzipSync(body, { level: 9 }).length };
    });
    const sum = (key) => resources.reduce((a, r) => a + r[key], 0);
    reports[name] = {
      entry,
      buildRoot: webRoot,
      method: "[实测] index.html script/link 静态集合（未执行 JS；动态请求未计入）",
      firstLoad: {
        fileCount: resources.length,
        rawBytes: sum("raw"),
        gzip9Bytes: sum("gzip"),
        includesFavicon: resources.some((r) => /\.(png|svg)$/.test(r.path)),
        resources: resources.sort((a, b) => b.raw - a.raw),
      },
      localeChunksInFirstLoad: resources.filter((r) => /\/assets\/(?:am|ar|be|es|fa|fr|ko|my|prs|ps|ru|so|ti|zh-TW)-/.test(r.path)).length,
    };
  }
  return {
    label: "[实测] M0-c 前端首屏基线（静态资源集合）",
    capturedAt: new Date().toISOString(),
    command: "node ui/scripts/first-load-baseline.mjs --static",
    note: "Static-served built web assets, uncompressed transport; gzip9 computed on response bodies. No Cage backend running.",
    results: reports,
  };
}

if (process.argv.includes("--static")) {
  const report = staticFirstLoadReport();
  const text = JSON.stringify(report, null, 2) + "\n";
  if (outFile) { await writeFile(outFile, text); console.log(`Wrote ${outFile}`); }
  for (const [name, r] of Object.entries(report.results)) {
    console.log(`${name}: first-load raw=${(r.firstLoad.rawBytes / 1024).toFixed(1)}KB gzip9=${(r.firstLoad.gzip9Bytes / 1024).toFixed(1)}KB files=${r.firstLoad.fileCount} localeChunks=${r.localeChunksInFirstLoad}`);
  }
  process.exit(0);
}

const server = await startStaticServer(webRoot);
const base = `http://127.0.0.1:${server.address().port}`;
let browser;
try {
  const engines = require(engineName);
  browser = await engines.chromium.launch({ headless: true, executablePath });

  const results = {};
  for (const [name, entry] of [["desktop", "index.html"], ["mobile", "mobile.html"]]) {
    const context = await browser.newContext({ viewport: { width: 1280, height: 850 } });
    const page = await context.newPage();
    const resources = new Map();
    let statusCalls = 0;
    let loadCompleted = false;

    await page.addInitScript(() => {
      window.__paint = {};
      window.__longTasks = 0;
      new PerformanceObserver((list) => {
        for (const e of list.getEntries()) window.__paint[e.name] = e.startTime;
      }).observe({ type: "paint", buffered: true });
      new PerformanceObserver((list) => {
        window.__longTasks += list.getEntries().length;
      }).observe({ type: "longtask", buffered: true });
    });

    page.on("response", async (response) => {
      const url = response.url();
      if (!url.startsWith(base)) return;
      const path = new URL(url).pathname;
      if (path.includes("/api/status")) statusCalls++;
      try {
        const body = await response.body();
        resources.set(path, {
          raw: body.length,
          gzip: gzipSync(body, { level: 9 }).length,
          duringLoad: !loadCompleted,
        });
      } catch { /* request aborted or no body */ }
    });

    const t0 = Date.now();
    await page.goto(`${base}/${entry}`, { waitUntil: "load" });
    await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
    loadCompleted = true;
    const wallLoadMs = Date.now() - t0;

    const timing = await page.evaluate(() => {
      const nav = performance.getEntriesByType("navigation")[0] || {};
      return {
        domContentLoadedMs: nav.domContentLoadedEventEnd ?? null,
        loadEventEndMs: nav.loadEventEnd ?? null,
        fcpMs: window.__paint["first-contentful-paint"] ?? null,
        longTasks: window.__longTasks,
      };
    });

    const cdp = await context.newCDPSession(page);
    await cdp.send("Performance.enable");
    const m0 = Object.fromEntries((await cdp.send("Performance.getMetrics")).metrics.map((m) => [m.name, m.value]));
    const statusBeforeIdle = statusCalls;
    await new Promise((r) => setTimeout(r, idleMs));
    const m1 = Object.fromEntries((await cdp.send("Performance.getMetrics")).metrics.map((m) => [m.name, m.value]));
    const idleStatusCalls = statusCalls - statusBeforeIdle;

    const all = [...resources.entries()].map(([path, v]) => ({ path, ...v }));
    const firstLoad = all.filter((r) => r.duringLoad);
    const sum = (list, key) => list.reduce((a, r) => a + r[key], 0);
    const localeChunks = all.filter((r) => /\/assets\/(?:am|ar|be|es|fa|fr|ko|my|prs|ps|ru|so|ti|zh-TW)-/.test(r.path));

    results[name] = {
      entry,
      buildRoot: webRoot,
      firstLoad: {
        fileCount: firstLoad.length,
        rawBytes: sum(firstLoad, "raw"),
        gzip9Bytes: sum(firstLoad, "gzip"),
        includesFavicon: firstLoad.some((r) => /\.(png|svg)$/.test(r.path)),
        resources: firstLoad.sort((a, b) => b.raw - a.raw),
      },
      localeChunksInFirstLoad: localeChunks.filter((r) => r.duringLoad).length,
      timings: { ...timing, wallLoadMs, ttiProxyNote: "load + 2 rAF + longtask count; NOT true TTI (needs M1 CPU-idle/long-task marks)" },
      idle: {
        windowMs: idleMs,
        jsHeapUsedBytesAtLoad: m0.JSHeapUsedSize ?? null,
        jsHeapUsedBytesAfterIdle: m1.JSHeapUsedSize ?? null,
        statusCallsPerWindow: idleStatusCalls,
        statusCallsPerMinute: +(idleStatusCalls * 60000 / idleMs).toFixed(1),
        note: "CDP JSHeapUsedSize is browser heap, NOT host cage RSS; /api/status count is the S2 SSE baseline",
      },
    };
    await context.close();
  }

  const report = {
    label: "[实测] M0-c 前端首屏基线",
    capturedAt: new Date().toISOString(),
    command: "node ui/scripts/first-load-baseline.mjs",
    browser: engineName,
    executablePath: executablePath || "playwright bundled",
    note: "Static-served built web assets, uncompressed transport; gzip9 computed on response bodies. No Cage backend running.",
    results,
  };
  const text = JSON.stringify(report, null, 2) + "\n";
  if (outFile) {
    await writeFile(outFile, text);
    console.log(`Wrote ${outFile}`);
  }
  for (const [name, r] of Object.entries(results)) {
    console.log(
      `${name}: first-load raw=${(r.firstLoad.rawBytes / 1024).toFixed(1)}KB ` +
      `gzip9=${(r.firstLoad.gzip9Bytes / 1024).toFixed(1)}KB ` +
      `files=${r.firstLoad.fileCount} localeChunks=${r.localeChunksInFirstLoad} ` +
      `FCP=${r.timings.fcpMs?.toFixed(1)}ms load=${r.timings.loadEventEndMs?.toFixed(1)}ms ` +
      `longTasks=${r.timings.longTasks} idleStatus=${r.idle.statusCallsPerMinute}/min`
    );
  }
} finally {
  await browser?.close();
  server.close();
}
