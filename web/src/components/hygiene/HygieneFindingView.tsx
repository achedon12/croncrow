import { useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { EyeOff, Undo2 } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { HYGIENE_NOTE_MAX, SEVERITY_TONE, explanationKey, hygieneVars, monthName, suggestionKey } from '../../lib/hygiene'
import { useFormat } from '../../lib/useFormat'
import { useCan } from '../../lib/session'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { HygieneFinding } from '../../lib/types'
import { Badge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { CodeBox } from '../ui/CodeBox'
import { Dialog } from '../ui/Dialog'
import { Field, control } from '../ui/Form'
import { InlineError } from '../ui/States'
import { useToast } from '../ui/toast-context'

function IgnoreDialog({ finding, onClose }: { finding: HygieneFinding; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [note, setNote] = useState('')
  const tooLong = [...note].length > HYGIENE_NOTE_MAX
  const save = useMutation({
    mutationFn: () => api.ignoreHygiene(finding.job_id, finding.check, note.trim()),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['hygiene'] })
      toast.show(t('hygiene.ignoredToast'), 'success')
      onClose()
    },
  })
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (!tooLong) save.mutate()
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('hygiene.ignoreTitle')}
      description={t('hygiene.ignoreLead', { check: t(`hygiene.check.${finding.check}`), job: finding.job_label })}
      icon={<EyeOff className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="hygiene-ignore-form" variant="primary" loading={save.isPending} disabled={tooLong}>
            {t('hygiene.ignore')}
          </Button>
        </>
      }
    >
      <form id="hygiene-ignore-form" onSubmit={submit} className="space-y-3">
        <Field
          label={t('hygiene.note')}
          optional={t('common.optional')}
          help={t('hygiene.noteHelp')}
          error={tooLong ? t('hygiene.noteTooLong', { max: HYGIENE_NOTE_MAX }) : undefined}
        >
          <textarea value={note} onChange={(event) => setNote(event.target.value)} rows={3} className={cn(control, 'h-auto py-2')} />
        </Field>
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

/** A finding: what is wrong, what to do, the fixed line to copy, and for editors of the job's team, ignore or check again. */
export function HygieneFindingView({ finding, showJob = true }: { finding: HygieneFinding; showJob?: boolean }) {
  const { t, locale } = useI18n()
  const f = useFormat()
  const toast = useToast()
  const queryClient = useQueryClient()
  const canEdit = useCan(finding.team_id, 'editor')
  const [ignoring, setIgnoring] = useState(false)
  const vars = hygieneVars(finding, { duration: (ms) => f.duration(ms), month: (m) => monthName(locale, m) })
  const unignore = useMutation({
    mutationFn: () => api.unignoreHygiene(finding.job_id, finding.check),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['hygiene'] })
      toast.show(t('hygiene.unignoredToast'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const title = t(`hygiene.check.${finding.check}`)
  return (
    <article aria-label={showJob ? `${title}: ${finding.job_label}` : title} className={cn('space-y-2.5 px-4 py-3.5 sm:px-5', finding.ignored && 'opacity-75')}>
      <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-2">
        <div className="min-w-0 flex-1 space-y-1">
          <p className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <Badge tone={SEVERITY_TONE[finding.severity]}>{t(`hygiene.severity.${finding.severity}`)}</Badge>
            <span className="font-medium text-fg">{title}</span>
            {showJob ? (
              <>
                <Link to={`/jobs/${finding.job_id}`} className="text-13 text-fg-2 hover:text-fg hover:underline" translate="no">
                  {finding.job_label}
                </Link>
                <Link to={`/hosts/${finding.host_id}`} className="text-13 text-fg-3 hover:text-fg hover:underline" translate="no">
                  {finding.hostname}
                </Link>
              </>
            ) : null}
          </p>
          {showJob ? (
            <p className="truncate font-mono text-xs text-fg-3" translate="no" title={`${finding.source}:${finding.line}`}>
              {finding.line ? `${finding.source}:${finding.line}` : finding.source}
              {finding.user ? ` · ${finding.user}` : ''}
            </p>
          ) : null}
        </div>
        {canEdit ? (
          finding.ignored ? (
            <Button size="sm" icon={<Undo2 className="size-4" aria-hidden="true" />} loading={unignore.isPending} onClick={() => unignore.mutate()}>
              {t('hygiene.unignore')}
            </Button>
          ) : (
            <Button size="sm" icon={<EyeOff className="size-4" aria-hidden="true" />} onClick={() => setIgnoring(true)}>
              {t('hygiene.ignore')}
            </Button>
          )
        ) : null}
      </div>
      <p className="text-sm text-fg-2">
        {t(explanationKey(finding), vars)}
        {finding.params.bashism ? ` ${t('hygiene.bashism')}` : ''}
      </p>
      <p className="text-sm text-fg">
        {t(suggestionKey(finding), vars)}
        {finding.check === 'root_user' ? ` ${t('hygiene.rootGuess')}` : ''}
      </p>
      {finding.fix ? (
        <div className="space-y-1">
          <p className="text-xs font-medium text-fg-3">{t(`hygiene.fix.${finding.fix_kind ?? 'line'}`)}</p>
          <CodeBox text={finding.fix} prompt={false} label={t(`hygiene.fix.${finding.fix_kind ?? 'line'}`)} />
        </div>
      ) : null}
      {finding.ignored ? (
        <p className="rounded-md bg-surface-2 px-3 py-2 text-13 text-fg-2">
          {t('hygiene.ignoredBy', { actor: finding.ignored.actor || t('hygiene.someone'), date: f.shortDateTime(finding.ignored.at) })}
          {finding.ignored.note ? <span className="block wrap-break-word text-fg">{finding.ignored.note}</span> : null}
        </p>
      ) : null}
      {ignoring ? <IgnoreDialog finding={finding} onClose={() => setIgnoring(false)} /> : null}
    </article>
  )
}
