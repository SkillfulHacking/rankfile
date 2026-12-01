import { defineConfig } from "vite";

// Relative base so the same build works on GitHub Pages (/rankfile/), at a domain root,
// or served by the relay on a mesh node.
export default defineConfig({
  base: "./",
  build: { target: "es2022", outDir: "dist", assetsInlineLimit: 0, sourcemap: false },
  test: { environment: "node" },
} as never);
