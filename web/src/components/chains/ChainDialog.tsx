import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link2 } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { useAllJobs } from '../../lib/queries'
import { useIsAdmin, useTeamsWith } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import type { Chain, ChainInput, Job } from '../../lib/types'
import { Dialog } from '../ui/Dialog'
import { Button } from '../ui/Button'
import { Checkbox, Field, Input, Select } from '../ui/Form'
import { InlineError } from '../ui/States'
import { useToast } from '../ui/toast-context'
import { CHAIN_WINDOW } from './chainState'

const jobText = (j: Job) => `${j.label} · ${j.hostname}`

/**
 * Creates a chain (chain undefined; upstream or downstream may be given)
 * or changes one's window and alerts.
 */
export function ChainDialog({ chain, upstream, downstream, onClose }: { chain?: Chain; upstream?: number; downstream?: number; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const jobs = useAllJobs()
  const isAdmin = useIsAdmin()
  const editable = new Set(useTeamsWith('editor').map((team) => team.id))
  const [up, setUp] = useState(String(chain?.upstream.id ?? upstream ?? ''))
  const [down, setDown] = useState(String(chain?.downstream.id ?? downstream ?? ''))
  const [window, setWindow] = useState(String(chain?.window_minutes ?? 60))
  const [missing, setMissing] = useState(chain?.alert_missing ?? true)
  const [afterFailure, setAfterFailure] = useState(chain?.alert_after_failure ?? true)
  const [errors, setErrors] = useState<Record<string, string>>({})
  const save = useMutation({
    mutationFn: (body: ChainInput) => (chain ? api.updateChain(chain.id, body) : api.createChain(body)),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['chains'] })
      toast.show(chain ? t('chains.saved') : t('chains.created'), 'success')
      onClose()
    },
  })
  const list = [...(jobs.data ?? [])].sort((a, b) => jobText(a).localeCompare(jobText(b)))
  // The chain belongs to the downstream job's team: its editors set it.
  const downstreams = list.filter((j) => isAdmin || (j.team_id !== undefined && editable.has(j.team_id)))
  const submit = (event: FormEvent) => {
    event.preventDefault()
    const found: Record<string, string> = {}
    const minutes = Number(window)
    if (!Number.isInteger(minutes) || minutes < CHAIN_WINDOW.min || minutes > CHAIN_WINDOW.max) found.window = t('settings.range', CHAIN_WINDOW)
    if (!chain) {
      if (!up) found.up = t('channels.required')
      if (!down) found.down = t('channels.required')
      else if (down === up) found.down = t('chains.sameJob')
    }
    setErrors(found)
    if (Object.keys(found).length) return
    const body: ChainInput = { window_minutes: minutes, alert_missing: missing, alert_after_failure: afterFailure }
    save.mutate(chain ? body : { ...body, upstream_job_id: Number(up), downstream_job_id: Number(down) })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={chain ? t('chains.edit') : t('chains.newTitle')}
      description={t('chains.dialogLead')}
      icon={<Link2 className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="chain-form" variant="primary" loading={save.isPending}>
            {chain ? t('common.save') : t('chains.create')}
          </Button>
        </>
      }
    >
      <form id="chain-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('chains.upstream')} help={t('chains.upstreamHelp')} error={errors.up}>
          <Select name="upstream" value={up} onChange={(event) => setUp(event.target.value)} disabled={Boolean(chain)}>
            <option value="">{t('escalation.pick')}</option>
            {list.map((j) => (
              <option key={j.id} value={j.id}>
                {jobText(j)}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={t('chains.downstream')} help={t('chains.downstreamHelp')} error={errors.down}>
          <Select name="downstream" value={down} onChange={(event) => setDown(event.target.value)} disabled={Boolean(chain)}>
            <option value="">{t('escalation.pick')}</option>
            {(chain ? list : downstreams).map((j) => (
              <option key={j.id} value={j.id}>
                {jobText(j)}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={t('chains.window')} help={t('chains.windowHelp')} error={errors.window}>
          <Input name="window" type="number" inputMode="numeric" min={CHAIN_WINDOW.min} max={CHAIN_WINDOW.max} value={window} onChange={(event) => setWindow(event.target.value)} />
        </Field>
        <fieldset className="space-y-2">
          <legend className="mb-1 text-13 font-medium text-fg">{t('chains.alerts')}</legend>
          <Checkbox name="alert_missing" checked={missing} onChange={(event) => setMissing(event.target.checked)} label={t('chains.alertMissing')} />
          <Checkbox name="alert_after_failure" checked={afterFailure} onChange={(event) => setAfterFailure(event.target.checked)} label={t('chains.alertAfterFailure')} />
        </fieldset>
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}
