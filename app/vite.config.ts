import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5183,
    strictPort: true,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: false,
      },
      '/dav/': { target: 'http://127.0.0.1:8080', changeOrigin: false },
      '/d/': { target: 'http://127.0.0.1:8080', changeOrigin: false },
      '/oauth': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: false,
      },
      '/metrics': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: false,
      },
    },
  },
});
