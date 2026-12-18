import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { createBrowserRouter } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { Providers } from './Providers'
import { routes } from './routes'
import { detectLocale, loadLocale } from './i18n/messages'
import { registerServiceWorker } from './lib/webpush'
import '@fontsource-variable/ibm-plex-sans/wght.css'
import '@fontsource-variable/jetbrains-mono/wght.css'
import './index.css'

async function start() {
  // `npm run dev:mock`: answer /api from in-browser fixtures. Removed from production builds.
  if (import.meta.env.MODE === 'mock') {
    const { startMockWorker } = await import('./mocks/browser')
    await startMockWorker()
  }
  // Load the reader's language before the first render, so English never flashes.
  await loadLocale(detectLocale()).catch(() => undefined)
  registerServiceWorker()
  const router = createBrowserRouter(routes)
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <Providers>
        <RouterProvider router={router} />
      </Providers>
    </StrictMode>,
  )
}

void start()
