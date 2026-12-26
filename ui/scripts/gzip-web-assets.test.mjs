import { mkdtempSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { gunzipSync } from "node:zlib";
import test from "node:test";
import assert from "node:assert/strict";
import { gzipWebAssets, webSuffix } from "./gzip-web-assets.mjs";

test("the embedded copy holds only gzip files of the built UI", () => {
  const root = mkdtempSync(join(tmpdir(), "cage-gzip-web-"));
  try {
    const web = join(root, "internal/desktopclient/web");
    mkdirSync(join(web, "assets"), { recursive: true });
    writeFileSync(join(web, "index.html"), "<html>entry</html>");
    writeFileSync(join(web, "assets/main.js"), "export const value = 1;".repeat(64));

    const result = gzipWebAssets(root);
    assert.equal(result.files, 2);
    assert.equal(result.rawBytes, "<html>entry</html>".length + "export const value = 1;".repeat(64).length);
    assert.ok(result.gzipBytes < result.rawBytes);

    const embed = join(root, "internal/desktopclient/webembed");
    assert.deepEqual(readdirSync(embed).sort(), [`assets`, `index.html${webSuffix}`]);
    assert.deepEqual(readdirSync(join(embed, "assets")), [`main.js${webSuffix}`]);
    assert.equal(gunzipSync(readFileSync(join(embed, "index.html.gz"))).toString(), "<html>entry</html>");
    assert.equal(
      gunzipSync(readFileSync(join(embed, `assets/main.js${webSuffix}`))).toString(),
      "export const value = 1;".repeat(64),
    );

    // A rebuild replaces the previous copy instead of adding to it.
    writeFileSync(join(web, "index.html"), "<html>next</html>");
    assert.equal(gzipWebAssets(root).files, 2);
    assert.equal(gunzipSync(readFileSync(join(embed, "index.html.gz"))).toString(), "<html>next</html>");
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("an empty UI build leaves nothing to embed", () => {
  const root = mkdtempSync(join(tmpdir(), "cage-gzip-web-empty-"));
  try {
    mkdirSync(join(root, "internal/desktopclient/web"), { recursive: true });
    assert.throws(() => gzipWebAssets(root), /No built UI files to embed/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
