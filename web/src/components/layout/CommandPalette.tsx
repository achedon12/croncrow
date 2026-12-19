import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { Bookmark, CornerDownLeft, FileSearch, Keyboard, Palette, Regex, Search, Server, Tag, Users } from 'lucide-react'
import { api } from '../../lib/api'
import { cn } from '../../lib/cn'
import { useHosts, useSavedViews } from '../../lib/queries'
import { viewHref } from '../../lib/views'
import { useI18n } from '../../i18n/useI18n'
import { useTheme } from '../../theme/useTheme'
import { THEMES, THEME_LABELS } from '../../theme/themes'
import { JOB_STATUS, TYPE_ICON, toneFill } from '../ui/status'
import { Kbd } from '../ui/Badge'
import { Spinner } from '../ui/Spinner'
import { ALL_NAV_ITEMS, PALETTE_PAGES, visibleItems } from './nav'
import { useCanAny, useIsAdmin } from '../../lib/session'
import type { Job } from '../../lib/types'
import { MODE_ICONS } from './modeIcons'

interface Command {
  id: string
  group: string
  label: string
  hint?: string
  icon: ReactNode
  run: () => void
  keywords?: string
}

function matches(text: string, query: string) {
  const haystack = text.toLocaleLowerCase()
  return query
    .toLocaleLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((word) => haystack.includes(word))
}

/** True on Apple platforms, where the shortcut is ⌘K rather than Ctrl+K. */
/** Search jobs and hosts, jump to a page, or switch the theme, from the keyboard. */
export function CommandPalette({ open, onClose, onShortcuts }: { open: boolean; onClose: () => void; onShortcuts?: () => void }) {
  const ref = useRef<HTMLDialogElement>(null)
  const input = useRef<HTMLInputElement>(null)
  const listId = useId()
  const { t, tn } = useI18n()
  const navigate = useNavigate()
  const isAdmin = useIsAdmin()
  const isTeamAdmin = useCanAny('admin')
  const { setTheme, setMode } = useTheme()
  const [query, setQuery] = useState('')
  const [debounced, setDebounced] = useState('')
  const [active, setActive] = useState(0)
  const hosts = useHosts(open)
  const views = useSavedViews(undefined, open)

  useEffect(() => {
    const dialog = ref.current
    if (!dialog) return
    if (open && !dialog.open) {
      dialog.showModal?.()
      input.current?.focus()
    }
    if (!open && dialog.open) dialog.close?.()
  }, [open])

  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(query.trim()), 150)
    return () => window.clearTimeout(timer)
  }, [query])

  const searching = debounced !== ''
  // Without a query, the first jobs; with one, the jobs, hosts and tags the server finds.
  const recent = useQuery({
    queryKey: ['jobs', 'palette'],
    queryFn: () => api.jobs({ page: 1 }, 8),
    enabled: open && !searching,
    staleTime: 15_000,
  })
  const found = useQuery({
    queryKey: ['search', 'palette', debounced],
    queryFn: async () => {
      const [jobs, hosts, tags] = await Promise.all([api.search(debounced, 'jobs'), api.search(debounced, 'hosts'), api.search(debounced, 'tags')])
      return { jobs: jobs.jobs, hosts: hosts.hosts, tags: tags.tags }
    },
    enabled: open && searching,
    placeholderData: keepPreviousData,
    staleTime: 15_000,
    retry: false,
  })
  const fetching = searching ? found.isFetching : recent.isFetching

  const go = (to: string) => () => {
    onClose()
    navigate(to)
  }

  const commands = useMemo<Command[]>(() => {
    const q = query.trim()
    const list: Command[] = []
    const jobList = searching ? (found.data?.jobs ?? []) : (recent.data?.items ?? [])
    for (const job of jobList) {
      const TypeIcon = TYPE_ICON[job.type]
      const status = 'status' in job ? (job as Job).status : null
      list.push({
        id: `job-${job.id}`,
        group: t('palette.jobs'),
        label: job.label,
        hint: job.type === 'push' ? t('checks.hostName') : job.hostname,
        icon: (
          <span className="relative">
            <TypeIcon className="size-4 text-fg-3" aria-hidden="true" />
            {status ? (
              <span aria-hidden="true" className={cn('absolute -right-0.5 -bottom-0.5 size-1.5 rounded-full ring-1 ring-surface', toneFill[JOB_STATUS[status].tone])} />
            ) : null}
          </span>
        ),
        run: go(`/jobs/${job.id}`),
      })
    }
    const hostList = searching ? (found.data?.hosts ?? []) : (hosts.data ?? []).filter((host) => !q || matches(`${host.hostname} ${host.os}`, q))
    for (const host of hostList) {
      list.push({
        id: `host-${host.id}`,
        group: t('palette.hosts'),
        label: host.hostname,
        hint: host.status === 'online' ? t('host.online') : t('host.offline'),
        icon: <Server className={cn('size-4', host.status === 'online' ? 'text-fg-3' : 'text-danger')} aria-hidden="true" />,
        run: go(`/hosts/${host.id}`),
      })
    }
    for (const tag of searching ? (found.data?.tags ?? []) : []) {
      list.push({
        id: `tag-${tag.tag}`,
        group: t('palette.tags'),
        label: tag.tag,
        hint: tn('jobs.count', tag.jobs),
        icon: <Tag className="size-4 text-fg-3" aria-hidden="true" />,
        run: go(`/jobs?tag=${encodeURIComponent(tag.tag)}`),
      })
    }
    if (q) {
      list.push({
        id: 'search-output',
        group: t('palette.search'),
        label: t('palette.searchOutput', { query: q }),
        icon: <FileSearch className="size-4 text-fg-3" aria-hidden="true" />,
        run: go(`/search?${new URLSearchParams({ q, scope: 'output' }).toString()}`),
      })
      list.push({
        id: 'search-output-regex',
        group: t('palette.search'),
        label: t('palette.searchOutputRegex', { query: q }),
        icon: <Regex className="size-4 text-fg-3" aria-hidden="true" />,
        run: go(`/search/output?${new URLSearchParams({ q, mode: 'regex' }).toString()}`),
      })
      list.push({
        id: 'search-all',
        group: t('palette.search'),
        label: t('palette.searchAll', { query: q }),
        icon: <Search className="size-4 text-fg-3" aria-hidden="true" />,
        run: go(`/search?${new URLSearchParams({ q }).toString()}`),
      })
    }
    // Saved views: by name, the caller's own and those shared with their teams.
    const savedViews: Command[] = (views.data ?? []).map((view) => ({
      id: `view-${view.id}`,
      group: t('palette.views'),
      label: t('palette.view', { name: view.name }),
      hint: t(view.kind === 'jobs' ? 'nav.jobs' : 'nav.runs'),
      keywords: `${view.name} ${view.team_name ?? ''}`,
      icon: view.team_id ? <Users className="size-4 text-fg-3" aria-hidden="true" /> : <Bookmark className="size-4 text-fg-3" aria-hidden="true" />,
      run: go(viewHref(view)),
    }))
    list.push(...savedViews.filter((c) => !q || matches(`${c.label} ${c.keywords}`, q)))
    const pages: Command[] = [...visibleItems(ALL_NAV_ITEMS, isAdmin, isTeamAdmin), ...PALETTE_PAGES].map((item) => {
      const Icon = item.icon
      return {
        id: `page-${item.to}`,
        group: t('palette.pages'),
        label: t(item.label),
        icon: <Icon className="size-4 text-fg-3" aria-hidden="true" />,
        run: go(item.to),
      }
    })
    const appearance: Command[] = [
      ...(['light', 'dark', 'system'] as const).map((mode) => {
        const Icon = MODE_ICONS[mode]
        return {
          id: `mode-${mode}`,
          group: t('palette.appearance'),
          label: t(`palette.mode.${mode}`),
          icon: <Icon className="size-4 text-fg-3" aria-hidden="true" />,
          run: () => {
            setMode(mode)
            onClose()
          },
        }
      }),
      ...THEMES.map((name) => ({
        id: `theme-${name}`,
        group: t('palette.appearance'),
        label: t('palette.theme', { theme: THEME_LABELS[name] }),
        icon: <Palette className="size-4 text-fg-3" aria-hidden="true" />,
        run: () => {
          setTheme(name)
          onClose()
        },
      })),
    ]
    const help: Command[] = onShortcuts
      ? [
          {
            id: 'shortcuts',
            group: t('palette.help'),
            label: t('shortcuts.title'),
            hint: '?',
            keywords: t('shortcuts.keywords'),
            icon: <Keyboard className="size-4 text-fg-3" aria-hidden="true" />,
            run: () => {
              onClose()
              onShortcuts()
            },
          },
        ]
      : []
    list.push(...pages.filter((c) => !q || matches(c.label, q)))
    list.push(...appearance.filter((c) => (q ? matches(c.label, q) : false)))
    list.push(...help.filter((c) => (q ? matches(`${c.label} ${c.keywords}`, q) : true)))
    return list
    // `go` only depends on navigate and onClose.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [recent.data, found.data, searching, hosts.data, views.data, query, t, tn, setMode, setTheme, onClose, onShortcuts, navigate, isAdmin, isTeamAdmin])

  const current = Math.min(active, Math.max(0, commands.length - 1))

  useEffect(() => {
    document.getElementById(`${listId}-${current}`)?.scrollIntoView({ block: 'nearest' })
  }, [current, listId])

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault()
      if (!commands.length) return
      const step = event.key === 'ArrowDown' ? 1 : -1
      setActive((current + step + commands.length) % commands.length)
    } else if (event.key === 'Enter') {
      event.preventDefault()
      commands[current]?.run()
    }
  }

  const close = () => {
    setQuery('')
    setActive(0)
    onClose()
  }

  let lastGroup = ''

  return (
    // A click on the backdrop closes the palette; Escape is handled natively by <dialog>.
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-noninteractive-element-interactions
    <dialog
      ref={ref}
      aria-label={t('palette.title')}
      onCancel={(event) => {
        event.preventDefault()
        close()
      }}
      onClick={(event) => {
        if (event.target === event.currentTarget) close()
      }}
      onClose={() => {
        if (open) close()
      }}
      className="m-0 mx-auto mt-[max(1rem,10dvh)] w-[calc(100%-1.5rem)] max-w-xl overflow-hidden rounded-xl border border-border bg-surface p-0 text-fg shadow-lg overscroll-contain open:flex open:flex-col motion-safe:open:animate-[pop-in_140ms_var(--ease-out-soft)]"
    >
      {open ? (
        <>
          <div className="flex items-center gap-2.5 border-b border-border px-4">
            <Search className="size-4 shrink-0 text-fg-3" aria-hidden="true" />
            <input
              ref={input}
              type="text"
              role="combobox"
              aria-expanded="true"
              aria-controls={listId}
              aria-autocomplete="list"
              aria-activedescendant={commands.length ? `${listId}-${current}` : undefined}
              aria-label={t('palette.search')}
              placeholder={t('palette.placeholder')}
              value={query}
              onChange={(event) => {
                setQuery(event.target.value)
                setActive(0)
              }}
              onKeyDown={onKeyDown}
              autoComplete="off"
              spellCheck={false}
              className="h-13 min-w-0 flex-1 bg-transparent text-base text-fg placeholder:text-fg-3 focus:outline-none sm:text-sm"
            />
            {fetching ? <Spinner className="size-4 text-fg-3" /> : null}
            <span className="hidden sm:contents">
              <Kbd>Esc</Kbd>
            </span>
          </div>
          <ul id={listId} role="listbox" aria-label={t('palette.results')} className="scroll-thin max-h-[min(26rem,60dvh)] overflow-y-auto p-1.5">
            {commands.length === 0 ? (
              <li role="presentation" className="px-3 py-10 text-center text-sm text-fg-3">
                {fetching ? t('common.loading') : t('palette.empty')}
              </li>
            ) : (
              commands.map((command, index) => {
                const header = command.group !== lastGroup ? command.group : null
                lastGroup = command.group
                return (
                  <li key={command.id} role="presentation">
                    {header ? (
                      <p role="presentation" className="px-2.5 pt-2.5 pb-1 text-xs font-medium text-fg-3">
                        {header}
                      </p>
                    ) : null}
                    {/* Keys are handled by the combobox input (aria-activedescendant). */}
                    {/* eslint-disable-next-line jsx-a11y/click-events-have-key-events */}
                    <div
                      id={`${listId}-${index}`}
                      role="option"
                      aria-selected={index === current}
                      tabIndex={-1}
                      onClick={command.run}
                      onMouseMove={() => index !== current && setActive(index)}
                      className={cn(
                        'flex h-10 cursor-pointer items-center gap-3 rounded-lg px-2.5 text-sm',
                        index === current ? 'bg-surface-2 text-fg' : 'text-fg-2',
                      )}
                    >
                      <span className="grid size-5 shrink-0 place-items-center">{command.icon}</span>
                      <span
                        className="min-w-0 flex-1 truncate"
                        translate={command.id.startsWith('job') || command.id.startsWith('host') || command.id.startsWith('tag') ? 'no' : undefined}
                      >
                        {command.label}
                      </span>
                      {command.hint ? <span className="max-w-[40%] shrink-0 truncate text-xs text-fg-3">{command.hint}</span> : null}
                      {index === current ? <CornerDownLeft className="size-3.5 shrink-0 text-fg-3" aria-hidden="true" /> : null}
                    </div>
                  </li>
                )
              })
            )}
          </ul>
          <div className="hidden items-center gap-4 border-t border-border bg-surface-2/60 px-4 py-2 text-xs text-fg-3 sm:flex">
            <span className="flex items-center gap-1.5">
              <Kbd>↑</Kbd>
              <Kbd>↓</Kbd>
              {t('palette.move')}
            </span>
            <span className="flex items-center gap-1.5">
              <Kbd>↵</Kbd>
              {t('palette.open')}
            </span>
          </div>
        </>
      ) : null}
    </dialog>
  )
}
