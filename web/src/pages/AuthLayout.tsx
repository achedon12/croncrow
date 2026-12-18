import type { ReactNode } from 'react'
import { Mark } from '../components/Logo'
import { LanguageSwitcher, ThemeSwitcher } from '../components/layout/Preferences'

/** Centered card for the setup and sign-in pages. */
export function AuthLayout({ title, lead, children }: { title: string; lead: string; children: ReactNode }) {
  return (
    <div className="flex min-h-dvh flex-col bg-bg">
      <div className="flex justify-end gap-2 p-4">
        <LanguageSwitcher className="w-36" />
        <ThemeSwitcher className="w-32" />
      </div>
      <main id="main" className="flex flex-1 items-start justify-center px-4 pb-16 pt-4 sm:items-center sm:pt-0">
        <div className="w-full max-w-sm">
          <div className="mb-7 flex flex-col items-center text-center">
            <Mark size={52} />
            <h1 className="mt-5 text-2xl font-semibold tracking-tight text-fg">{title}</h1>
            <p className="mt-2 text-[0.9375rem] text-pretty text-muted">{lead}</p>
          </div>
          <div className="rounded-2xl border border-line bg-surface p-5 shadow-sm sm:p-6">{children}</div>
        </div>
      </main>
    </div>
  )
}
