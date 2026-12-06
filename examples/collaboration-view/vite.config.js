import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// Demo-only, fixed loopback origin. No credentials, writes, arbitrary targets,
// TLS bypasses or public listener. Preview serves only the recorded example.
const paths = new Set(['/api/v1/dashboard', '/api/v1/events/stream']);
export default defineConfig({
  base: './',
  plugins: [react(), {
    name: 'agentiplex-read-only-demo',
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        if (!req.url?.startsWith('/api/')) return next();
        if (req.method !== 'GET' || !paths.has(req.url)) {
          res.statusCode = 403;
          return res.end('Read-only demo API');
        }
        next();
      });
    },
  }],
  server: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    cors: false,
    proxy: Object.fromEntries([...paths].map(path => [
      '^' + path + '$',
      {
        target: 'http://127.0.0.1:18080',
        configure(proxy) {
          proxy.on('proxyReq', request => {
            request.removeHeader('authorization');
            request.removeHeader('cookie');
          });
        },
      },
    ])),
  },
  preview: { host: '127.0.0.1', port: 4173, strictPort: true, proxy: {}, cors: false },
});
