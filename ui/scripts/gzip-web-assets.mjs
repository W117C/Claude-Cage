// Store the UI build for embedding as gzip-compressed files only.
// The Go executable embeds internal/desktopclient/webembed/*.gz; the raw build
// in internal/desktopclient/web stays where verify-build.mjs and the baseline
// collectors read it, so the executable carries one compressed copy of each
// file instead of both a raw and a compressed one.
import { mkdirSync, readFileSync, readdirSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";

const defaultRoot = fileURLToPath(new URL("../..", import.meta.url));
export const webSuffix = ".gz";

export function gzipWebAssets(root = defaultRoot) {
  const source = resolve(root, "internal/desktopclient/web");
  const target = resolve(root, "internal/desktopclient/webembed");
  rmSync(target, { recursive: true, force: true });
  mkdirSync(target, { recursive: true });
  let files = 0;
  let rawBytes = 0;
  let gzipBytes = 0;
  const compress = (directory) => {
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      const file = join(directory, entry.name);
      if (entry.isDirectory()) { compress(file); continue; }
      const body = readFileSync(file);
      const compressed = gzipSync(body, { level: 9 });
      const out = join(target, relative(source, file) + webSuffix);
      mkdirSync(dirname(out), { recursive: true });
      writeFileSync(out, compressed);
      files += 1;
      rawBytes += body.length;
      gzipBytes += compressed.length;
    }
  };
  compress(source);
  if (files === 0) throw new Error(`No built UI files to embed: ${source}`);
  return { source, target, files, rawBytes, gzipBytes };
}

// Compare real paths so a symlinked checkout still runs the command.
if (process.argv[1] && realpathSync(resolve(process.argv[1])) === realpathSync(fileURLToPath(import.meta.url))) {
  const result = gzipWebAssets(process.argv[2] ? resolve(process.argv[2]) : defaultRoot);
  console.log(`Embedded ${result.files} gzip-compressed UI files: ${result.rawBytes} raw -> ${result.gzipBytes} bytes.`);
}
