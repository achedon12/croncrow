import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ListChecks, Tag, Target, Users } from 'lucide-react'
import { api } from '../../lib/api'
import { control } from '../ui/Form'
import { cn } from '../../lib/cn'
import { errorMessage } from '../../lib/errors'
import { useAllJobs, useTags } from '../../lib/queries'
import { useIsAdmin, useTeamsWith } from '../../lib/session'
import { SLO_LIMITS, SLO_WINDOWS, validObjective } from '../../lib/slo'
import { useI18n } from '../../i18n/useI18n'
import type { Job, SLO, SLOInput, SLOTarget } from '../../lib/types'
import { Dialog } from '../ui/Dialog'
import { Button } from '../ui/Button'
import { Field, Input, Segmented, Select } from '../ui/Form'
import { InlineError } from '../ui/States'
import { useToast } from '../ui/toast-context'
import { TeamPicker } from '../teams/TeamPicker'

const jobText = (j: Pick<Job, 'label' | 'hostname'>) => `${j.label} · ${j.hostname}`
const text = (v: number | null | undefined) => (v === null || v === undefined ? '' : String(v))

/** Creates an objective (slo undefined; a job may be given) or changes one. */
export function SLODialog({ slo, job, onClose, onSaved }: { slo?: SLO; job?: number; onClose: () => void; onSaved?: (slo: SLO) => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const jobs = useAllJobs()
  const tags = useTags()
  const isAdmin = useIsAdmin()
  const editorTeams = useTeamsWith('editor')
  const editable = new Set(editorTeams.map((team) => team.id))
  const [name, setName] = useState(slo?.name ?? '')
  const [description, setDescription] = useState(slo?.description ?? '')
  const [target, setTarget] = useState<SLOTarget>(slo?.target ?? 'job')
  const [jobId, setJobId] = useState(String(slo?.job_id ?? job ?? ''))
  const [search, setSearch] = useState('')
  const [tag, setTag] = useState(slo?.tag ?? '')
  const [team, setTeam] = useState<number | undefined>(slo && slo.target !== 'job' ? slo.team_id : undefined)
  const [windowDays, setWindowDays] = useState(String(slo?.window_days ?? 30))
  const [success, setSuccess] = useState(slo ? text(slo.success_objective) : '99.5')
  const [punctuality, setPunctuality] = useState(slo ? text(slo.punctuality_objective) : '99')
  const [budget, setBudget] = useState(text(slo?.alert_budget_percent))
  const [burn, setBurn] = useState(text(slo?.alert_burn_rate))
  const [errors, setErrors] = useState<Record<string, string>>({})
  const save = useMutation({
    mutationFn: (body: SLOInput) => (slo ? api.updateSLO(slo.id, body) : api.createSLO(body)),
    onSuccess: (saved) => {
      void queryClient.invalidateQueries({ queryKey: ['slos'] })
      toast.show(slo ? t('slo.saved') : t('slo.created'), 'success')
      onSaved?.(saved)
      onClose()
    },
  })
  const needle = search.trim().toLowerCase()
  const choices = [...(jobs.data ?? [])]
    .filter((j) => !j.removed && (isAdmin || (j.team_id !== undefined && editable.has(j.team_id))))
    .filter((j) => !needle || jobText(j).toLowerCase().includes(needle) || String(j.id) === jobId)
    .sort((a, b) => jobText(a).localeCompare(jobText(b)))
  const tagList = [...(tags.data ?? []).map((x) => x.tag), ...(slo?.tag && !tags.data?.some((x) => x.tag === slo.tag) ? [slo.tag] : [])].sort()
  const submit = (event: FormEvent) => {
    event.preventDefault()
    const found: Record<string, string> = {}
    if (!name.trim()) found.name = t('channels.required')
    else if ([...name.trim()].length > SLO_LIMITS.nameMax) found.name = t('slo.tooLong', { max: SLO_LIMITS.nameMax })
    if ([...description.trim()].length > SLO_LIMITS.descriptionMax) found.description = t('slo.tooLong', { max: SLO_LIMITS.descriptionMax })
    if (target === 'job' && !jobId) found.job = t('channels.required')
    if (target === 'tag' && !tag) found.tag = t('channels.required')
    for (const [key, value] of [
      ['success', success],
      ['punctuality', punctuality],
    ] as const) {
      if (value.trim() && !validObjective(value)) found[key] = t('slo.objectiveRange', { min: SLO_LIMITS.objectiveMin, max: SLO_LIMITS.objectiveMax })
    }
    if (!success.trim() && !punctuality.trim()) found.success = t('slo.oneObjective')
    const budgetN = Number(budget)
    if (budget.trim() && (!Number.isInteger(budgetN) || budgetN < 0 || budgetN > SLO_LIMITS.budgetAlertMax)) {
      found.budget = t('settings.range', { min: 0, max: SLO_LIMITS.budgetAlertMax })
    }
    const burnN = Number(burn)
    if (burn.trim() && (!Number.isFinite(burnN) || burnN < SLO_LIMITS.burnRateMin || burnN > SLO_LIMITS.burnRateMax)) {
      found.burn = t('settings.range', { min: SLO_LIMITS.burnRateMin, max: SLO_LIMITS.burnRateMax })
    }
    setErrors(found)
    if (Object.keys(found).length) return
    const body: SLOInput = {
      name: name.trim(),
      description: description.trim(),
      target,
      window_days: Number(windowDays),
      success_objective: success.trim() ? Number(success) : null,
      punctuality_objective: punctuality.trim() ? Number(punctuality) : null,
      alert_budget_percent: budget.trim() ? budgetN : null,
      alert_burn_rate: burn.trim() ? burnN : null,
    }
    if (target === 'job') body.job_id = Number(jobId)
    else {
      if (target === 'tag') body.tag = tag
      if (team !== undefined) body.team_id = team
    }
    save.mutate(body)
  }
  const singleTeam = editorTeams.length === 1 ? editorTeams[0] : undefined
  return (
    <Dialog
      open
      onClose={onClose}
      size="lg"
      title={slo ? t('slo.edit') : t('slo.newTitle')}
      description={t('slo.dialogLead')}
      icon={<Target className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="slo-form" variant="primary" loading={save.isPending}>
            {slo ? t('common.save') : t('slo.create')}
          </Button>
        </>
      }
    >
      <form id="slo-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('slo.name')} error={errors.name}>
          <Input name="name" value={name} maxLength={SLO_LIMITS.nameMax} onChange={(event) => setName(event.target.value)} />
        </Field>
        <Field label={t('slo.description')} optional={t('common.optional')} error={errors.description}>
          <textarea
            name="description"
            rows={2}
            maxLength={SLO_LIMITS.descriptionMax}
            className={cn(control, 'min-h-16 py-2')}
            value={description}
            onChange={(event) => setDescription(event.target.value)}
          />
        </Field>
        <div className="space-y-1.5">
          <span className="block text-13 font-medium text-fg">{t('slo.target')}</span>
          <Segmented
            label={t('slo.target')}
            value={target}
            onChange={setTarget}
            options={[
              { value: 'job', label: t('slo.target.job'), icon: ListChecks },
              { value: 'tag', label: t('slo.target.tag'), icon: Tag },
              { value: 'team', label: t('slo.target.team'), icon: Users },
            ]}
          />
          <p className="text-xs text-fg-3">{t(`slo.targetHelp.${target}`)}</p>
        </div>
        {target === 'job' ? (
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t('slo.findJob')}>
              <Input name="job_search" type="search" value={search} onChange={(event) => setSearch(event.target.value)} placeholder={t('slo.findJobPlaceholder')} />
            </Field>
            <Field label={t('slo.job')} error={errors.job}>
              <Select name="job" value={jobId} onChange={(event) => setJobId(event.target.value)}>
                <option value="">{t('escalation.pick')}</option>
                {slo?.job && !choices.some((j) => j.id === slo.job!.id) ? <option value={slo.job.id}>{jobText(slo.job)}</option> : null}
                {choices.map((j) => (
                  <option key={j.id} value={j.id}>
                    {jobText(j)}
                  </option>
                ))}
              </Select>
            </Field>
          </div>
        ) : (
          <div className="grid gap-3 sm:grid-cols-2">
            {target === 'tag' ? (
              <Field label={t('slo.tag')} error={errors.tag}>
                <Select name="tag" value={tag} onChange={(event) => setTag(event.target.value)}>
                  <option value="">{t('escalation.pick')}</option>
                  {tagList.map((x) => (
                    <option key={x} value={x}>
                      {x}
                    </option>
                  ))}
                </Select>
              </Field>
            ) : null}
            {singleTeam && !isAdmin ? (
              <p className="self-end text-sm text-fg-2">{t('slo.teamTarget', { team: singleTeam.name })}</p>
            ) : (
              <TeamPicker value={team} onChange={setTeam} need="editor" help={t('slo.teamHelp')} />
            )}
          </div>
        )}
        <Field label={t('slo.window')} help={t('slo.windowHelp')}>
          <Select name="window" value={windowDays} onChange={(event) => setWindowDays(event.target.value)}>
            {SLO_WINDOWS.map((d) => (
              <option key={d} value={d}>
                {t('slo.windowDays', { days: d })}
              </option>
            ))}
          </Select>
        </Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('slo.successObjective')} help={t('slo.successHelp')} optional="%" error={errors.success}>
            <Input name="success_objective" inputMode="decimal" value={success} onChange={(event) => setSuccess(event.target.value)} placeholder="99.5" />
          </Field>
          <Field label={t('slo.punctualityObjective')} help={t('slo.punctualityHelp')} optional="%" error={errors.punctuality}>
            <Input name="punctuality_objective" inputMode="decimal" value={punctuality} onChange={(event) => setPunctuality(event.target.value)} placeholder="99" />
          </Field>
        </div>
        <fieldset className="space-y-3">
          <legend className="mb-1 text-13 font-medium text-fg">{t('slo.alerts')}</legend>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t('slo.budgetAlert')} help={t('slo.budgetAlertHelp')} optional={t('common.optional')} error={errors.budget}>
              <Input name="alert_budget_percent" type="number" inputMode="numeric" min={0} max={SLO_LIMITS.budgetAlertMax} value={budget} onChange={(event) => setBudget(event.target.value)} />
            </Field>
            <Field label={t('slo.burnAlert')} help={t('slo.burnAlertHelp')} optional={t('common.optional')} error={errors.burn}>
              <Input name="alert_burn_rate" inputMode="decimal" value={burn} onChange={(event) => setBurn(event.target.value)} placeholder="14.4" />
            </Field>
          </div>
          <p className="text-xs text-fg-3">{t('slo.alertsHelp')}</p>
        </fieldset>
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}
