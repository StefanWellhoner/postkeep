import react, { reactCompilerPreset } from "@vitejs/plugin-react";
import babel from "@rolldown/plugin-babel";
import { defineConfig } from "vite";

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), babel({ presets: [reactCompilerPreset()] })],
  server: {
    proxy: {
      "/api": "http://127.0.0.1:8080",
      "/in": "http://127.0.0.1:8080",
    },
  },
  build: {
    rollupOptions: {
      output: {
        // Keep vendor (React and the router) in one hashed chunk so the
        // app and lazy pages stay small. CI checks committed dist matches
        // a clean `pnpm install --frozen-lockfile && pnpm run build`.
        manualChunks(id) {
          if (id.includes("node_modules")) {
            return "vendor";
          }
        },
      },
    },
  },
});
