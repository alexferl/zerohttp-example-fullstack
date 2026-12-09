import fs from "node:fs"
import path from "node:path"

import solid from "@solidjs/vite-plugin"
import { defineConfig, type Plugin } from "vitest/config"

// The Go API listens here during development. Override with API_URL.
const apiURL = process.env.API_URL ?? "http://localhost:8080"

// emptyOutDir wipes the directory before each build, which would also delete
// the .gitignore that keeps web/dist present in a fresh checkout. The Go
// embed directive needs at least one file there, so write it back after the
// bundle is emitted.
function keepDistPlaceholder(): Plugin {
  return {
    name: "keep-dist-placeholder",
    closeBundle() {
      fs.writeFileSync(path.resolve(import.meta.dirname, "dist/.gitignore"), "*\n!.gitignore\n")
    },
  }
}

export default defineConfig({
  plugins: [solid(), keepDistPlaceholder()],

  build: {
    target: "es2023",
    // The production build is embedded in the Go binary and served from the
    // same origin, so absolute /assets paths are correct.
    outDir: "dist",
    emptyOutDir: true,
  },

  server: {
    open: "/",
    // Forward API calls to the Go server so cookies stay first-party and
    // `npm run dev` works against `make run`.
    proxy: {
      "/api": {
        target: apiURL,
        changeOrigin: false,
      },
    },
  },

  test: {
    environment: "jsdom",
    setupFiles: ["./test/setup.ts"],
    coverage: {
      provider: "v8",
      reporter: ["text", "json", "html", "lcov"],
      reportsDirectory: "./coverage",
      exclude: ["tests/**", "examples/**", "docs/**", "*.config.ts", "**/*.test.ts", "**/*.test.tsx", "coverage/**"],
    },
  },
})
