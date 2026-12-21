import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()],
  build: {
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (!id.includes('node_modules')) return;
          if (/[\\/]node_modules[\\/](react|react-dom|scheduler)[\\/]/.test(id)) {
            return 'react-vendor';
          }
          if (/[\\/]node_modules[\\/]lucide-react[\\/]/.test(id)) {
            return 'lucide-icons';
          }
        },
      },
    },
  },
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
