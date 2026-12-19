import { Fragment, type ReactNode } from 'react'
import { Keyboard } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import type { MessageKey } from '../../i18n/en'
import { isApple } from '../../lib/platform'
import { Dialog } from '../ui/Dialog'
import { Kbd } from '../ui/Badge'

/** While "g" waits for its second key: a small hint on screen, and the same in words for screen readers. */
export function ShortcutPending({ pending }: { pending: boolean }) {
  const { t } = useI18n()
  return (
    <>
      <p className="sr-only" aria-live="polite" aria-atomic="true">
        {pending ? t('shortcuts.pending') : ''}
      </p>
      {pending ? (
        <div
          aria-hidden="true"
          className="pointer-events-none fixed inset-x-0 bottom-[calc(5.5rem+env(safe-area-inset-bottom))] z-40 flex justify-center lg:bottom-6"
        >
          <span className="flex items-center gap-2 rounded-full border border-border bg-surface px-3.5 py-1.5 text-13 text-fg-2 shadow-lg motion-safe:animate-[pop-in_140ms_var(--ease-out-soft)]">
            <Kbd>g</Kbd>
            {t('shortcuts.pendingHint')}
          </span>
        </div>
      ) : null}
    </>
  )
}

type Row = { keys: ReactNode[][]; label: MessageKey }

/** Keys pressed one after the other ("g then o"), or alternatives. */
function Keys({ keys }: { keys: ReactNode[][] }) {
  const { t } = useI18n()
  return (
    <span className="flex flex-wrap items-center justify-end gap-1">
      {keys.map((combo, i) => (
        <Fragment key={i}>
          {i > 0 ? <span className="px-0.5 text-xs text-fg-3">{t('shortcuts.then')}</span> : null}
          {combo.map((key, j) => (
            <Kbd key={j} className="h-6 min-w-6 px-1.5 text-xs">
              {key}
            </Kbd>
          ))}
        </Fragment>
      ))}
    </span>
  )
}

/** The list of shortcuts, opened with "?" or from the command palette. */
export function ShortcutsHelp({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const apple = isApple()
  const groups: { title: MessageKey; rows: Row[] }[] = [
    {
      title: 'shortcuts.navigation',
      rows: [
        { keys: [['g'], ['o']], label: 'shortcuts.goOverview' },
        { keys: [['g'], ['j']], label: 'shortcuts.goJobs' },
        { keys: [['g'], ['h']], label: 'shortcuts.goHosts' },
      ],
    },
    {
      title: 'shortcuts.lists',
      rows: [
        { keys: [['j']], label: 'shortcuts.next' },
        { keys: [['k']], label: 'shortcuts.previous' },
        { keys: [['Enter']], label: 'shortcuts.open' },
      ],
    },
    {
      title: 'shortcuts.general',
      rows: [
        { keys: [['/']], label: 'shortcuts.search' },
        { keys: [[apple ? '⌘' : 'Ctrl', 'K']], label: 'shortcuts.palette' },
        { keys: [['?']], label: 'shortcuts.help' },
        { keys: [['Esc']], label: 'shortcuts.close' },
      ],
    },
  ]
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={t('shortcuts.title')}
      description={t('shortcuts.lead')}
      icon={<Keyboard className="size-5 text-fg-3" aria-hidden="true" />}
    >
      <div className="grid gap-5 sm:grid-cols-2">
        {groups.map((group) => (
          <section key={group.title} aria-labelledby={`shortcuts-${group.title}`} className="min-w-0 sm:last:col-span-2">
            <h3 id={`shortcuts-${group.title}`} className="mb-1.5 text-xs font-medium text-fg-3">
              {t(group.title)}
            </h3>
            <dl className="divide-y divide-border rounded-lg border border-border">
              {group.rows.map((row) => (
                <div key={row.label} className="flex items-center justify-between gap-3 px-3 py-2">
                  <dt className="min-w-0 text-sm text-fg-2">{t(row.label)}</dt>
                  <dd className="shrink-0">
                    <Keys keys={row.keys} />
                  </dd>
                </div>
              ))}
            </dl>
          </section>
        ))}
      </div>
    </Dialog>
  )
}
