/// <reference types="node" />
import { readdirSync, readFileSync, existsSync, statSync, writeFileSync } from "node:fs";
import { brotliCompressSync, gzipSync, constants as zc } from "node:zlib";
import { join } from "node:path";
import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// During development the UI talks to a StrataOS backend (the test VM by default).
const target = (globalThis as { process?: { env: Record<string, string | undefined> } }).process?.env.STRATA_API ?? "http://localhost:7070";

// The PDF viewer's data files (CJK character maps, standard fonts, JPEG 2000 /
// JBIG2 decoders, colour profiles) are served by the NAS itself under
// /pdfjs/: no CDN, works offline.
const pdfjsDirs = ["cmaps", "standard_fonts", "wasm", "iccs"];
const pdfjsRoot = join(import.meta.dirname, "node_modules/pdfjs-dist");
function pdfjsAssets(): Plugin {
  return {
    name: "strata-pdfjs-assets",
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const m = req.url?.match(/^\/pdfjs\/([a-z_]+)\/([\w.-]+)$/);
        const file = m && pdfjsDirs.includes(m[1]) ? join(pdfjsRoot, m[1], m[2]) : "";
        if (!file || !existsSync(file)) return next();
        if (file.endsWith(".wasm")) res.setHeader("Content-Type", "application/wasm");
        res.end(readFileSync(file));
      });
    },
    generateBundle() {
      for (const dir of pdfjsDirs) {
        for (const f of readdirSync(join(pdfjsRoot, dir))) {
          const p = join(pdfjsRoot, dir, f);
          if (statSync(p).isFile() && !f.startsWith("LICENSE")) this.emitFile({ type: "asset", fileName: `pdfjs/${dir}/${f}`, source: readFileSync(p) });
        }
      }
    },
  };
}

// Precompressed copies of the text files (<file>.br and <file>.gz), served by
// the daemon to browsers that accept them (backend/internal/api/compress.go):
// the interface is about four times smaller on the wire, compressed once here
// instead of on every request.
const compressible = /\.(js|mjs|css|html|svg|json|webmanifest|txt|wasm|ttf|otf)$/;
function precompress(): Plugin {
  let outDir = "";
  return {
    name: "strata-precompress",
    apply: "build",
    configResolved(c) {
      outDir = c.build.outDir.startsWith("/") ? c.build.outDir : join(c.root, c.build.outDir);
    },
    closeBundle() {
      const walk = (dir: string) => {
        for (const f of readdirSync(dir)) {
          const p = join(dir, f);
          if (statSync(p).isDirectory()) walk(p);
          else if (compressible.test(f)) {
            const raw = readFileSync(p);
            if (raw.length < 1024) continue;
            const br = brotliCompressSync(raw, { params: { [zc.BROTLI_PARAM_QUALITY]: 11, [zc.BROTLI_PARAM_SIZE_HINT]: raw.length } });
            const gz = gzipSync(raw, { level: 9 });
            if (br.length < raw.length * 0.9) writeFileSync(p + ".br", br);
            if (gz.length < raw.length * 0.9) writeFileSync(p + ".gz", gz);
          }
        }
      };
      walk(outDir);
    },
  };
}

export default defineConfig({
  plugins: [react(), tailwindcss(), pdfjsAssets(), precompress()],
  build: {
    outDir: "../backend/web/dist",
    emptyOutDir: true,
    chunkSizeWarningLimit: 1500,
  },
  server: {
    port: 5173,
    proxy: {
      "/api": {
        target,
        changeOrigin: true,
        ws: true,
        // The backend rejects cross-origin writes: present requests as same-origin.
        headers: { origin: target },
      },
    },
  },
});
