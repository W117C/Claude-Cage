// M0-c: static first-load Gate baseline for the built workbench assets.
// Measures raw and gzip-9 bytes of the exact script/link set in index.html and
// mobile.html (favicon included), on disk with no browser and no dependencies.
// Browser interaction metrics (FCP/LCP/TTI/heap/idle polling) live in
// first-paint-baseline.mjs; keep this command strictly static for CI.
import { writeFile } from "node:fs/promises";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";

const uiRoot = fileURLToPath(new URL("..", import.meta.url));
const webRoot = process.env.CAGE_WEB_ROOT || resolve(uiRoot, "../internal/desktopclient/web");
const outFile = process.env.CAGE_BASELINE_OUT || "";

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

