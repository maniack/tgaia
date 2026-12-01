import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
export default defineConfig({
  plugins: [react()],
  base: "/ui/",
  build: { outDir: "../internal/webui/react", emptyOutDir: true },
  server: {
    proxy: {
      "/api": "http://127.0.0.1:18080",
      "/login": "http://127.0.0.1:18080",
      "/auth": "http://127.0.0.1:18080",
    },
  },
});
