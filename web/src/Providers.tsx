import { useState, type ReactNode } from 'react'
import { QueryClientProvider, type QueryClient } from '@tanstack/react-query'
import { createQueryClient } from './lib/queryClient'
import { I18nProvider } from './i18n/I18nProvider'
import type { Locale } from './i18n/context'
import { ThemeProvider } from './theme/ThemeProvider'
import { ToastProvider } from './components/ui/ToastProvider'
import { NowProvider } from './lib/NowProvider'

export function Providers({ children, client, locale }: { children: ReactNode; client?: QueryClient; locale?: Locale }) {
  const [queryClient] = useState(() => client ?? createQueryClient())
  return (
    <QueryClientProvider client={queryClient}>
      <I18nProvider initialLocale={locale}>
        <ThemeProvider>
          <NowProvider>
            <ToastProvider>{children}</ToastProvider>
          </NowProvider>
        </ThemeProvider>
      </I18nProvider>
    </QueryClientProvider>
  )
}
