import type { ReactNode } from 'react'
import { CircleAlert, CircleCheck, Hourglass } from 'lucide-react'
import { CrowMark, Wordmark } from '../components/Logo'
import { LanguagePicker, ModePicker } from '../components/layout/Appearance'
import { useI18n } from '../i18n/useI18n'
import { cn } from '../lib/cn'
import { useTheme } from '../theme/useTheme'

type Tick = 's' | 'f' | 'm'

/** A few made-up jobs drawn like the app shows them: the brand panel's picture. */
const SAMPLE: { name: string; host: string; schedule: string; ticks: Tick[]; state: 'ok' | 'failing' | 'missed' }[] = [
  { name: 'pg-dump-s3.timer', host: 'db-1', schedule: '*-*-* 02:30:00', ticks: 'ssssssssssssssfs'.split('') as Tick[], state: 'ok' },
  { name: 'certbot renew', host: 'web-1', schedule: '17 */12 * * *', ticks: 'ssssssssssssssss'.split('') as Tick[], state: 'ok' },
  { name: 'sitemap-generate.sh', host: 'web-1', schedule: '0 3 * * *', ticks: 'sssssssssssssfff'.split('') as Tick[], state: 'failing' },
  { name: 'vacuumdb', host: 'db-1', schedule: '0 4 * * 0', ticks: 'sssssssssssssssm'.split('') as Tick[], state: 'missed' },
  { name: 'restic backup', host: 'backup-1', schedule: '45 1 * * *', ticks: 'ssssssssssssssss'.split('') as Tick[], state: 'ok' },
]

const TICK: Record<Tick, string> = {
  s: 'bg-success/80',
  f: 'bg-danger',
  m: 'bg-[repeating-linear-gradient(135deg,var(--warning)_0_2px,transparent_2px_4px)] ring-1 ring-inset ring-warning/70',
}

const STATE = {
  ok: { icon: CircleCheck, className: 'text-success' },
  failing: { icon: CircleAlert, className: 'text-danger' },
  missed: { icon: Hourglass, className: 'text-warning' },
}

function BrandPanel() {
  const { t } = useI18n()
  const { theme } = useTheme()
  return (
    <aside
      aria-hidden="true"
      data-theme={theme}
      data-mode="dark"
      className="relative hidden overflow-hidden border-r border-border bg-nav text-fg lg:flex lg:flex-col lg:justify-between lg:p-10 xl:p-14"
    >
      {/* A faint grid, like a schedule. */}
      <div className="pointer-events-none absolute inset-0 bg-[linear-gradient(to_right,color-mix(in_srgb,var(--fg)_5%,transparent)_1px,transparent_1px),linear-gradient(to_bottom,color-mix(in_srgb,var(--fg)_5%,transparent)_1px,transparent_1px)] bg-[size:48px_48px] [mask-image:radial-gradient(ellipse_at_30%_40%,black,transparent_75%)]" />
      <div className="pointer-events-none absolute -top-40 -left-40 size-[36rem] rounded-full bg-accent/10 blur-3xl" />

      <div className="relative flex items-center gap-2.5 text-fg">
        <CrowMark className="size-8" />
        <span className="text-lg font-semibold tracking-tight">croncrow</span>
      </div>

      <div className="relative">
        <p className="max-w-md text-[2rem] leading-tight font-semibold tracking-tight text-balance text-fg xl:text-4xl">{t('auth.tagline')}</p>
        <p className="mt-4 max-w-md text-[0.9375rem] text-pretty text-fg-2">{t('auth.pitch')}</p>

        <div className="mt-10 max-w-lg overflow-hidden rounded-xl border border-border bg-surface/70 shadow-lg backdrop-blur-sm">
          <ul className="divide-y divide-border">
            {SAMPLE.map((job) => {
              const { icon: Icon, className } = STATE[job.state]
              return (
                <li key={job.name} className="flex items-center gap-3 px-4 py-3">
                  <Icon className={cn('size-4 shrink-0', className)} />
                  <div className="min-w-0 flex-1">
                    <p className="truncate font-mono text-[0.8125rem] text-fg">{job.name}</p>
                    <p className="mt-0.5 truncate text-xs text-fg-3">
                      {job.host} · <span className="font-mono">{job.schedule}</span>
                    </p>
                  </div>
                  <span className="flex h-5 items-end gap-[2px]">
                    {job.ticks.map((tick, i) => (
                      <span key={i} className={cn('w-[5px] rounded-[1.5px]', tick === 's' ? 'h-3.5' : 'h-5', TICK[tick])} />
                    ))}
                  </span>
                </li>
              )
            })}
          </ul>
        </div>
      </div>

      <p className="relative text-xs text-fg-3">{t('auth.footer')}</p>
    </aside>
  )
}

/** The setup and sign-in pages: the brand on the left on wide screens, the form on the right. */
export function AuthLayout({ title, lead, children }: { title: string; lead: ReactNode; children: ReactNode }) {
  return (
    <div className="grid min-h-dvh grid-cols-[minmax(0,1fr)] bg-canvas lg:grid-cols-[minmax(0,1.1fr)_minmax(0,1fr)]">
      <BrandPanel />
      <div className="flex min-h-dvh flex-col">
        <header className="flex items-center justify-between gap-3 px-4 pt-[max(1rem,env(safe-area-inset-top))] sm:px-6">
          <span className="min-w-0 lg:invisible">
            <span className="xs:hidden">
              <Wordmark compact />
            </span>
            <span className="hidden xs:inline">
              <Wordmark />
            </span>
          </span>
          <div className="flex min-w-0 items-center gap-2">
            <LanguagePicker className="w-32 xs:w-36" />
            <ModePicker iconOnly size="sm" />
          </div>
        </header>
        <main id="main" className="flex flex-1 items-start justify-center px-4 pt-10 pb-16 sm:items-center sm:px-6 sm:pt-0">
          <div className="w-full max-w-sm motion-safe:animate-[rise-in_200ms_var(--ease-out-soft)]">
            <h1 className="text-2xl font-semibold tracking-tight text-fg">{title}</h1>
            <p className="mt-2 text-[0.9375rem] text-pretty text-fg-3">{lead}</p>
            <div className="mt-8">{children}</div>
          </div>
        </main>
      </div>
    </div>
  )
}
