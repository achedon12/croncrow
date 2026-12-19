import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useSearchParams } from 'react-router'
import { ArrowDownToLine, CircleCheck, CircleX, LoaderCircle, Radio, WifiOff, X } from 'lucide-react'
import { useLiveOutput, type LiveState } from '../../lib/useLiveOutput'
import { useFormat } from '../../lib/useFormat'
import { useI18n } from '../../i18n/useI18n'
import { cn } from '../../lib/cn'
import type { JobDetail, LiveEnd } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button, IconButton } from '../../components/ui/Button'
import { LogViewer } from '../../components/LogViewer'

function LiveStatus({ state, end }: { state: LiveState; end: LiveEnd | null }) {
  const { t } = useI18n()
  const f = useFormat()
  if (state === 'ended') {
    const ok = end?.status === 'success'
    const Icon = ok ? CircleCheck : CircleX
    return (
      <span className={cn('inline-flex items-center gap-1.5', ok ? 'text-success' : 'text-danger')}>
        <Icon className="size-4" aria-hidden="true" />
        {end?.exit_code != null ? t('live.finishedCode', { code: end.exit_code }) : t('live.finished')}
        {end?.duration_ms != null ? <span className="text-fg-3">· {f.duration(end.duration_ms)}</span> : null}
      </span>
    )
  }
  if (state === 'reconnecting') {
    return (
      <span className="inline-flex items-center gap-1.5 text-warning">
        <WifiOff className="size-4" aria-hidden="true" />
        {t('live.reconnecting')}
      </span>
    )
  }
  if (state === 'unavailable') return <span className="text-fg-3">{t('live.unavailable')}</span>
  return (
    <span className="inline-flex items-center gap-1.5 text-accent-text">
      <LoaderCircle className="size-4 motion-safe:animate-spin" aria-hidden="true" />
      {state === 'connecting' ? t('live.connecting') : t('live.running')}
    </span>
  )
}

/**
 * The output of a fully tracked job's running run, as the agent sends it.
 * It stays on screen once the run ended, until closed.
 */
export function LiveOutputPanel({ job, runId, onClose }: { job: JobDetail; runId: number; onClose: () => void }) {
  const { t } = useI18n()
  const f = useFormat()
  const queryClient = useQueryClient()
  const [params, setParams] = useSearchParams()
  const [follow, setFollow] = useState(true)
  const live = useLiveOutput(
    runId,
    (bytes) => `\x1b[2m[${t('live.skipped', { size: f.bytes(bytes) })}]\x1b[0m`,
    () => {
      void queryClient.invalidateQueries({ queryKey: ['jobs', job.id] })
      void queryClient.invalidateQueries({ queryKey: ['runs', runId] })
      void queryClient.invalidateQueries({ queryKey: ['trends', job.id] })
      void queryClient.invalidateQueries({ queryKey: ['jobs', 'list'] })
    },
  )
  const size = new TextEncoder().encode(live.text).length
  const ended = live.state === 'ended'

  const showRun = () => {
    const next = new URLSearchParams(params)
    next.set('run', String(runId))
    next.delete('compare')
    setParams(next, { replace: true, preventScrollReset: true })
    document.getElementById('output')?.scrollIntoView({ block: 'start' })
  }

  return (
    <Panel
      id="live"
      title={t('live.title')}
      description={<span role="status" data-testid="live-status"><LiveStatus state={live.state} end={live.end} /></span>}
      icon={<Radio className={cn('size-4', !ended && 'text-accent-text')} aria-hidden="true" />}
      actions={
        <>
          {ended ? (
            <Button size="xs" variant="ghost" onClick={showRun}>
              {t('live.viewRun')}
            </Button>
          ) : (
            <Button
              size="xs"
              variant="ghost"
              aria-pressed={follow}
              onClick={() => setFollow((value) => !value)}
              icon={<ArrowDownToLine className="size-4" aria-hidden="true" />}
              className={cn(follow && 'bg-accent-soft text-accent-text hover:bg-accent-soft')}
            >
              {t('live.follow')}
            </Button>
          )}
          {ended ? (
            <IconButton label={t('live.close')} size="sm" onClick={onClose}>
              <X className="size-4" aria-hidden="true" />
            </IconButton>
          ) : null}
        </>
      }
    >
      {live.text ? (
        <div data-testid="live-output">
          <LogViewer
            output={live.text}
            truncated={live.truncated}
            size={size}
            title={`${job.label} · #${runId}`}
            fileName={`${job.label}-run-${runId}-live`}
            follow={follow && !ended}
            onFollowChange={setFollow}
          />
        </div>
      ) : (
        <p data-testid="live-output" className="rounded-xl border border-dashed border-border-strong px-4 py-8 text-center text-sm text-fg-3">
          {ended ? t('log.empty') : t('live.waiting')}
        </p>
      )}
    </Panel>
  )
}
