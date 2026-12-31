/// <reference types="vitest/config" />

import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { existsSync, readFileSync, readdirSync, rmSync } from "node:fs";
import { basename, resolve } from "node:path";

let outDir = "";

export default defineConfig({
  plugins: [
    tailwindcss(),
    react(),
    {
      // uidist is git-ignored except placeholder.html, which lets a Go-only build compile; emptyOutDir would delete it.
      // buildStart runs before Vite copies public/ (brandmark.png) into outDir; a later hook would delete that copy.
      name: "empty-outdir-keep-placeholder",
      apply: "build",
      configResolved({ build }) {
        outDir = build.outDir;
      },
      buildStart() {
        for (const name of existsSync(outDir) ? readdirSync(outDir) : []) {
          if (name !== "placeholder.html") rmSync(resolve(outDir, name), { recursive: true, force: true });
        }
      },
    },
    {
      // PDF.js loads its decoder for black-and-white scans (JBIG2, CCITT) by name from /pdfjs/ (ai/attachments.ts).
      // The licences of PDF.js, the decoder, and the code the decoder and the worker were built with ship beside it
      // (NOTICE; the jbig2-fallback and glue families in packaging/licenses/pdfjs-codec-provenance.json).
      name: "pdfjs-scan-decoder",
      generateBundle() {
        const pdfjs = (path: string) => resolve(__dirname, "node_modules/pdfjs-dist", path);
        const codec = ["emscripten-LICENSE", "emscripten-glue-copyright", "emmalloc-copyright", "musl-MIT", "binaryen-LICENSE", "binaryen-helper-copyright"];
        for (const path of [
          pdfjs("wasm/jbig2_nowasm_fallback.js"),
          pdfjs("LICENSE"),
          pdfjs("wasm/LICENSE_JBIG2"),
          pdfjs("wasm/LICENSE_PDFJS_JBIG2"),
          ...codec.map((name) => resolve(__dirname, `../packaging/licenses/pdfjs-codec-${name}.txt`)),
        ]) {
          this.emitFile({ type: "asset", fileName: `pdfjs/${basename(path)}`, source: readFileSync(path) });
        }
      },
    },
  ],
  base: "/",
  test: {
    include: ["src/__tests__/**/*.{test,spec}.{ts,tsx}"],
  },
  build: {
    outDir: resolve(__dirname, "../obserp/internal/kernel/uidist"),
    emptyOutDir: false,
    sourcemap: false,
    target: "es2022",
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (id.includes("preload-helper") || id.includes("commonjsHelpers")) {
            return "react-vendor";
          }
          // Only pages that load on demand use these, so they stay out of the first download.
          if (/\/src\/lib\/(labels|workflow|expenseClaim|hospitalApi|dataFactory|botBenchmarkApi|aiKnowledge|ormApi|libraryApi)\.ts$/.test(id)) {
            return undefined;
          }
          if (
            id.includes("node_modules/lucide-react/") ||
            id.includes("/src/lib/") ||
            id.includes("/src/components/ai/streamClient") ||
            id.includes("/src/components/ai/MarkdownView") ||
            id.includes("/src/components/AuthGate") ||
            id.includes("/src/components/AccessLink") ||
            id.includes("/src/components/ToastProvider") ||
            id.includes("/src/components/DisplayModeProvider")
          ) {
            return "app-core";
          }
          if (id.includes("/src/components/World3D")) {
            return "office-3d";
          }
          if (id.includes("/src/components/ai/OcrWorkbenchPanel")) {
            return "ocr-workbench";
          }
          if (id.includes("/src/components/ai/DataFactory") || id.includes("/src/components/ai/dataFactory")) {
            return "data-factory";
          }
          if (id.includes("/src/components/remote/")) {
            return "remote-control";
          }
          if (
            id.includes("node_modules/three/") ||
            id.includes("node_modules/@react-three/") ||
            id.includes("node_modules/three-stdlib/")
          ) {
            return "three-vendor";
          }
          if (id.includes("node_modules/recharts") || id.includes("node_modules/victory-vendor")) {
            return "charts-vendor";
          }
          if (id.includes("node_modules/qrcode")) {
            return "pos-qr";
          }
          if (id.includes("node_modules/react-day-picker") || id.includes("node_modules/date-fns")) {
            return "calendar-vendor";
          }
          if (id.includes("/src/components/LazyPdfPreview")) {
            return "pdf-preview";
          }
          if (id.includes("node_modules/react/") || id.includes("node_modules/react-dom/") || id.includes("node_modules/scheduler/")) {
            return "react-vendor";
          }
          if (id.includes("node_modules/@tanstack/")) {
            return "tanstack-vendor";
          }
          return undefined;
        },
      },
    },
  },
});
