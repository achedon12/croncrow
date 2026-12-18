import type { ReactElement } from 'react'
import { render } from '@testing-library/react'
import { createMemoryRouter, RouterProvider, type RouteObject } from 'react-router'
import { Providers } from '../Providers'
import { createQueryClient } from '../lib/queryClient'
import { routes } from '../routes'
import type { Locale } from '../i18n/context'

/** Renders the whole app at `path`, against the mock API. */
export function renderApp(path: string, options: { locale?: Locale; routes?: RouteObject[] } = {}) {
  const client = createQueryClient()
  client.setDefaultOptions({ queries: { ...client.getDefaultOptions().queries, retry: false, refetchInterval: false } })
  const router = createMemoryRouter(options.routes ?? routes, { initialEntries: [path] })
  const result = render(
    <Providers client={client} locale={options.locale ?? 'en'}>
      <RouterProvider router={router} />
    </Providers>,
  )
  return { ...result, router, client }
}

export function renderWithProviders(ui: ReactElement, locale: Locale = 'en') {
  return render(<Providers locale={locale}>{ui}</Providers>)
}
