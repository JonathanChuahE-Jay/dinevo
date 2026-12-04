import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// API calls go to /v1 on the same origin; in dev the proxy forwards to the Go server.
const api = process.env.API_URL ?? "http://localhost:8080";
export default defineConfig({
  plugins: [react()],
  server: { port: 5173, host: true, watch: { usePolling: !!process.env.CHOKIDAR_USEPOLLING || process.cwd().startsWith("/mnt/") }, proxy: { "/v1": { target: api, ws: true }, "/healthz": api } },
  preview: { port: 5173 },
});
