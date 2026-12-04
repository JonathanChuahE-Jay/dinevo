import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5180,
    strictPort: true,
    host: true,
    watch: { usePolling: !!process.env.CHOKIDAR_USEPOLLING || process.cwd().startsWith('/mnt/') },
  },
  preview: { port: 5180, strictPort: true },
});
