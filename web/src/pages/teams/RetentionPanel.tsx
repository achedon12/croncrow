import { useRef, useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Archive, Eye } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useTeamRetention } from '../../lib/queries'
import { RETENTION } from '../../lib/limits'
import { useI18n } from '../../i18n/useI18n'
import type { RetentionPreview, Team, TeamRetentionInput } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Field, Input } from '../../components/ui/Form'
import { ErrorState, InlineError } from '../../components/ui/States'
import { Skeleton } from '../../components/ui/Skeleton'
import { useToast } from '../../components/ui/toast-context'
import { OutputSelect, PreviewBox, RuleSummary } from '../storage/RetentionParts'

/** A team's retention rule: its members see it, its admins set it after a preview of what it removes. */
export function RetentionPanel({ team }: { team: Team }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const canManage = team.my_role === 'admin'
  const current = useTeamRetention(team.id)
  const form = useRef<HTMLFormElement>(null)
  const [error, setError] = useState<string | null>(null)
  const [preview, setPreview] = useState<RetentionPreview | null>(null)
  const [deleting, setDeleting] = useState(false)
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: keys.teamRetention(team.id) })
    void queryClient.invalidateQueries({ queryKey: keys.storage })
    setPreview(null)
  }
  const save = useMutation({
    mutationFn: (body: TeamRetentionInput) => api.setTeamRetention(team.id, body),
    onSuccess: () => {
      refresh()
      toast.show(t('retention10.teamSaved', { name: team.name }), 'success')
    },
  })
  const check = useMutation({ mutationFn: (body: TeamRetentionInput) => api.previewTeamRetention(team.id, body), onSuccess: setPreview })
  const remove = useMutation({
    mutationFn: () => api.deleteTeamRetention(team.id),
    onSuccess: () => {
      refresh()
      setDeleting(false)
      toast.show(t('retention10.teamDeleted', { name: team.name }), 'success')
    },
  })
  const read = (): TeamRetentionInput | null => {
    const data = new FormData(form.current!)
    const raw = String(data.get('days') ?? '').trim()
    const days = raw === '' ? 0 : Number(raw)
    const size = Number(data.get('max_output_bytes') ?? 0)
    if (raw !== '' && (!Number.isInteger(days) || days < RETENTION.min || days > RETENTION.max)) setError(t('settings.range', RETENTION))
    else if (days === 0 && !size) setError(t('retention10.needOne'))
    else {
      setError(null)
      return { days, max_output_bytes: size }
    }
    return null
  }
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const body = read()
    if (body) save.mutate(body)
  }
  const rule = current.data?.rule ?? null
  const days = current.data?.retention_days ?? 0
  return (
    <Panel id={`team-${team.id}-retention`} title={t('retention10.teamTitle')} description={t('retention10.teamLead', { days })} icon={<Archive className="size-4" aria-hidden="true" />}>
      {current.isPending ? (
        <Skeleton className="h-16 rounded-lg" />
      ) : current.isError ? (
        <ErrorState error={current.error} onRetry={() => current.refetch()} />
      ) : (
        <div className="space-y-4">
          <div className="flex items-center justify-between gap-3">
            <p className="text-sm text-fg-2">{rule ? t('retention10.teamHas', { name: team.name }) : t('retention10.teamNone', { days })}</p>
            {rule ? <RuleSummary days={rule.days} maxOutput={rule.max_output_bytes} /> : null}
          </div>
          {canManage ? (
            <form
              ref={form}
              key={rule ? `${rule.id}-${rule.days}-${rule.max_output_bytes}` : 'none'}
              onSubmit={submit}
              onChange={() => setPreview(null)}
              className="space-y-3"
              noValidate
              aria-label={t('retention10.teamTitle')}
            >
              <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('settings.days')} error={error ?? undefined}>
                  <Input
                    name="days"
                    type="number"
                    inputMode="numeric"
                    min={RETENTION.min}
                    max={RETENTION.max}
                    defaultValue={rule ? rule.days || '' : ''}
                    className="tabular"
                    autoComplete="off"
                  />
                </Field>
                <Field label={t('retention10.output')}>
                  <OutputSelect name="max_output_bytes" defaultValue={rule?.max_output_bytes ?? 0} />
                </Field>
              </div>
              <p className="text-xs text-fg-3">{t('retention10.outputHelp')}</p>
              {preview ? <PreviewBox preview={preview} /> : null}
              <div className="flex flex-wrap justify-end gap-2">
                {rule ? (
                  <Button
                    variant="danger-ghost"
                    onClick={() => {
                      remove.reset()
                      setDeleting(true)
                    }}
                  >
                    {t('retention10.teamDelete')}
                  </Button>
                ) : null}
                <Button
                  icon={<Eye className="size-4" aria-hidden="true" />}
                  loading={check.isPending}
                  onClick={() => {
                    const body = read()
                    if (body) check.mutate(body)
                  }}
                >
                  {t('retention10.preview')}
                </Button>
                <Button type="submit" variant="primary" loading={save.isPending}>
                  {t('storage.saveRule')}
                </Button>
              </div>
              {check.isError ? <InlineError>{errorMessage(check.error, t)}</InlineError> : null}
              {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
            </form>
          ) : null}
        </div>
      )}
      <ConfirmDialog
        open={deleting}
        title={t('retention10.teamDeleteTitle', { name: team.name })}
        body={t('storage.deleteRuleBody', { days })}
        confirmLabel={t('common.delete')}
        onConfirm={() => remove.mutate()}
        onClose={() => setDeleting(false)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </Panel>
  )
}
