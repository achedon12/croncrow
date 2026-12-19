/// <reference types="vitest/config" />
import { defineConfig, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { msw } from 'msw/vite'
import { createHash } from 'node:crypto'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'

// The Go server embeds web/dist and needs it to exist in a clean checkout, so the
// tracked web/dist/.gitkeep is put back after Vite empties the folder.
function keepDistPlaceholder(): Plugin {
  return {
    name: 'croncrow-keep-dist-placeholder',
    apply: 'build',
    closeBundle() {
      const dist = resolve(import.meta.dirname, 'dist')
      mkdirSync(dist, { recursive: true })
      writeFileSync(resolve(dist, '.gitkeep'), '')
    },
  }
}

// The service worker (public/sw.js) names its cache after the build, so each
// release installs a new worker that drops the previous caches: the id is a hash
// of the built index.html, which changes with every asset hash.
function stampServiceWorker(): Plugin {
  return {
    name: 'croncrow-stamp-service-worker',
    apply: 'build',
    closeBundle() {
      const dist = resolve(import.meta.dirname, 'dist')
      const sw = resolve(dist, 'sw.js')
      // Read, then write back what was read: no separate existence check
      // that the file could outdate.
      let source: string
      try {
        source = readFileSync(sw, 'utf8')
      } catch (err) {
        if ((err as NodeJS.ErrnoException).code === 'ENOENT') return
        throw err
      }
      const build = createHash('sha256').update(readFileSync(resolve(dist, 'index.html'))).digest('hex').slice(0, 12)
      writeFileSync(sw, source.replace(`'__CRONCROW_BUILD__'`, `'${build}'`))
    },
  }
}

// `vite --mode mock` serves the UI against in-browser mocks (src/mocks) instead of
// a running server; every other mode proxies /api to the Go server.
export default defineConfig(({ mode }) => ({
  plugins: [react(), tailwindcss(), keepDistPlaceholder(), stampServiceWorker(), ...(mode === 'mock' ? [msw({ mode: 'worker-only' })] : [])],
  server: {
    port: 5173,
    proxy: mode === 'mock' ? undefined : { '/api': 'http://localhost:8080', '/install.sh': 'http://localhost:8080' },
  },
  build: { outDir: 'dist', emptyOutDir: true, sourcemap: false },
  test: {
    globals: true,
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    include: ['src/**/*.test.{ts,tsx}'],
    css: false,
    pool: 'forks',
    maxWorkers: 2,
  },
}))
