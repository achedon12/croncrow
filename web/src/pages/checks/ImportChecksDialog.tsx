import { useState, type ChangeEvent, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, FileUp, Import, KeyRound, ListChecks } from 'lucide-react'
import { api } from '../../lib/api'
import { cn } from '../../lib/cn'
import { errorMessage } from '../../lib/errors'
import { useI18n } from '../../i18n/useI18n'
import type { MessageKey } from '../../i18n/en'
import { useScheduleText } from '../../lib/useScheduleText'
import { useSession } from '../../lib/session'
import type { ImportAction, ImportItem, ImportNote, ImportResult, ImportSource, SessionTeam } from '../../lib/types'
import { Dialog } from '../../components/ui/Dialog'
import { Button } from '../../components/ui/Button'
import { Field, Input, Segmented, Select, control } from '../../components/ui/Form'
import { Badge } from '../../components/ui/Badge'
import { Callout, InlineError } from '../../components/ui/States'
import { useToast } from '../../components/ui/toast-context'
import type { Tone } from '../../components/ui/status'

/** The server's limit on a Cronitor export (docs/importers.md). */
export const CRONITOR_MAX = 1024 * 1024

const ACTION: Record<ImportAction, { tone: Tone; label: MessageKey }> = {
  create: { tone: 'success', label: 'import.action.create' },
  exists: { tone: 'neutral', label: 'import.action.exists' },
  skip: { tone: 'warning', label: 'import.action.skip' },
}

/** The reasons and notes of a preview the interface words itself; others show the server's message. */
const NOTE: Record<string, MessageKey> = {
  unsupported_type: 'import.note.unsupportedType',
  no_schedule: 'import.note.noSchedule',
  unsupported_schedule: 'import.note.unsupportedSchedule',
  period_too_short: 'import.note.periodTooShort',
  period_too_long: 'import.note.periodTooLong',
  unknown_timezone: 'import.note.unknownTimezone',
  tags_dropped: 'import.note.tagsDropped',
  grace_capped: 'import.note.graceCapped',
  paused: 'import.note.paused',
  name_shortened: 'import.note.nameShortened',
  duplicate: 'import.note.duplicate',
  exists: 'import.note.exists',
}

function useNoteText() {
  const { t } = useI18n()
  return (note: ImportNote) => {
    const key = NOTE[note.code]
    return key ? t(key, { detail: note.detail ?? '' }) : note.message
  }
}

function ItemRow({ item }: { item: ImportItem }) {
  const { t } = useI18n()
  const noteText = useNoteText()
  const check = item.check
  const expectation = useScheduleText({
    type: 'push',
    schedule: check?.schedule ?? '',
    check: check ? { period_seconds: check.period_seconds, next_expected_at: null, late: false } : undefined,
  })
  const action = ACTION[item.action]
  const notes = [...(item.reason ? [item.reason] : []), ...item.notes]
  return (
    <li className="grid gap-1 px-4 py-3 sm:grid-cols-[6.5rem_minmax(0,1fr)] sm:gap-3">
      <div>
        <Badge tone={action.tone}>{t(action.label)}</Badge>
      </div>
      <div className="min-w-0">
        <p className="truncate font-medium text-fg" translate="no">
          {check?.name ?? (item.source_name || item.source_id)}
        </p>
        {check ? (
          <p className="mt-0.5 text-xs text-fg-3">
            {expectation ?? check.schedule}
            {check.timezone ? ` · ${check.timezone}` : ''}
            {' · '}
            {t('import.grace', { minutes: check.grace_minutes })}
            {check.tags.length ? (
              <>
                {' · '}
                <span translate="no">{check.tags.join(', ')}</span>
              </>
            ) : null}
          </p>
        ) : null}
        {notes.length ? (
          <ul className="mt-1 space-y-0.5 text-xs text-fg-2">
            {notes.map((note, i) => (
              <li key={`${note.code}-${i}`}>{noteText(note)}</li>
            ))}
          </ul>
        ) : null}
      </div>
    </li>
  )
}

function Preview({ result }: { result: ImportResult }) {
  const { t } = useI18n()
  return (
    <div className="rounded-lg border border-border">
      <p className="border-b border-border px-4 py-2.5 text-13 text-fg-2" data-testid="import-summary">
        {t('import.summary', { create: result.create, skip: result.skip, exists: result.exists })}
      </p>
      {result.items.length ? (
        <ul className="max-h-[45dvh] divide-y divide-border overflow-y-auto" aria-label={t('import.previewList')}>
          {result.items.map((item, i) => (
            <ItemRow key={`${item.source_id}-${i}`} item={item} />
          ))}
        </ul>
      ) : (
        <p className="px-4 py-3 text-sm text-fg-3">{t('import.empty')}</p>
      )}
    </div>
  )
}

type Request = { source: 'healthchecks'; api_key: string; base_url?: string; team_id?: number } | { source: 'cronitor'; content: string; team_id?: number }

function send(request: Request, dryRun: boolean) {
  if (request.source === 'healthchecks') {
    return api.importHealthchecks({ api_key: request.api_key, base_url: request.base_url, team_id: request.team_id, dry_run: dryRun })
  }
  return api.importCronitor({ content: request.content, team_id: request.team_id, dry_run: dryRun })
}

/**
 * Imports push checks from Healthchecks.io or a Cronitor export: a preview
 * first, then the import. teams: where the user may add checks (null when
 * the server lists no teams).
 */
export function ImportChecksDialog({ open, onClose, teams }: { open: boolean; onClose: () => void; teams: SessionTeam[] | null }) {
  const { t, tn } = useI18n()
  // Another Healthchecks instance than healthchecks.io: server administrators only.
  const serverAdmin = useSession().data?.role === 'admin'
  const toast = useToast()
  const queryClient = useQueryClient()
  const [source, setSource] = useState<ImportSource>('healthchecks')
  const [apiKey, setApiKey] = useState('')
  const [baseUrl, setBaseUrl] = useState('')
  const [content, setContent] = useState('')
  const [team, setTeam] = useState<number | undefined>(teams && teams.length > 1 ? undefined : teams?.[0]?.id)
  const [errors, setErrors] = useState<Record<string, string>>({})
  // The request the shown preview is for: the import sends exactly that.
  const [previewed, setPreviewed] = useState<{ request: Request; result: ImportResult } | null>(null)

  const preview = useMutation({
    mutationFn: (request: Request) => send(request, true).then((result) => ({ request, result })),
    onSuccess: setPreviewed,
  })
  const apply = useMutation({
    mutationFn: (request: Request) => send(request, false),
    onSuccess: (result) => {
      void queryClient.invalidateQueries({ queryKey: ['jobs'] })
      toast.show(tn('import.done', result.created), 'success')
      onClose()
    },
  })

  const reset = () => {
    setPreviewed(null)
    preview.reset()
    apply.reset()
  }
  const upload = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    event.target.value = ''
    if (!file) return
    if (file.size > CRONITOR_MAX) {
      setErrors({ content: t('import.tooBig') })
      return
    }
    setContent(await file.text())
    setErrors({})
  }

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const found: Record<string, string> = {}
    if (teams && teams.length > 1 && team === undefined) found.team = t('import.teamRequired')
    let request: Request
    if (source === 'healthchecks') {
      if (!apiKey.trim()) found.api_key = t('channels.required')
      const url = baseUrl.trim()
      if (url && !/^https:\/\/[^\s/?#]+/i.test(url)) found.base_url = t('import.baseUrlInvalid')
      request = { source, api_key: apiKey.trim(), ...(url ? { base_url: url } : {}), ...(team !== undefined ? { team_id: team } : {}) }
    } else {
      if (!content.trim()) found.content = t('channels.required')
      else if (new Blob([content]).size > CRONITOR_MAX) found.content = t('import.tooBig')
      request = { source, content, ...(team !== undefined ? { team_id: team } : {}) }
    }
    setErrors(found)
    const first = Object.keys(found)[0]
    if (first) {
      event.currentTarget.querySelector<HTMLElement>(`[name="${first}"]`)?.focus()
      return
    }
    preview.mutate(request)
  }

  const footer = previewed ? (
    <>
      <Button onClick={reset} icon={<ArrowLeft className="size-4" aria-hidden="true" />}>
        {t('import.back')}
      </Button>
      <Button variant="primary" onClick={() => apply.mutate(previewed.request)} loading={apply.isPending} disabled={previewed.result.create === 0}>
        {tn('import.apply', previewed.result.create)}
      </Button>
    </>
  ) : (
    <>
      <Button onClick={onClose}>{t('common.cancel')}</Button>
      <Button type="submit" form="import-form" variant="primary" loading={preview.isPending} icon={<ListChecks className="size-4" aria-hidden="true" />}>
        {t('import.preview')}
      </Button>
    </>
  )

  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="lg"
      title={t('import.title')}
      description={t('import.lead')}
      icon={<Import className="size-5" aria-hidden="true" />}
      footer={footer}
    >
      {previewed ? (
        <div className="space-y-4" aria-live="polite">
          <Preview result={previewed.result} />
          {apply.isError ? <InlineError>{errorMessage(apply.error, t)}</InlineError> : null}
        </div>
      ) : (
        <form id="import-form" onSubmit={submit} className="space-y-4" noValidate>
          <Segmented<ImportSource>
            label={t('import.source')}
            value={source}
            onChange={(value) => {
              setSource(value)
              setErrors({})
              preview.reset()
            }}
            className="flex w-full [&>button]:flex-1"
            options={[
              { value: 'healthchecks', label: 'Healthchecks.io', icon: KeyRound },
              { value: 'cronitor', label: 'Cronitor', icon: FileUp },
            ]}
          />
          {source === 'healthchecks' ? (
            <>
              <Callout>{t('import.keyNotStored')}</Callout>
              <Field label={t('import.apiKey')} help={t('import.apiKeyHelp')} error={errors.api_key}>
                <Input
                  name="api_key"
                  type="password"
                  value={apiKey}
                  onChange={(e) => setApiKey(e.target.value)}
                  autoComplete="off"
                  spellCheck={false}
                  maxLength={128}
                  translate="no"
                />
              </Field>
              {serverAdmin ? (
                <Field label={t('import.baseUrl')} help={t('import.baseUrlHelp')} error={errors.base_url} optional={t('common.optional')}>
                  <Input
                    name="base_url"
                    type="url"
                    inputMode="url"
                    value={baseUrl}
                    onChange={(e) => setBaseUrl(e.target.value)}
                    placeholder="https://healthchecks.io"
                    autoComplete="off"
                    spellCheck={false}
                    maxLength={512}
                    translate="no"
                  />
                </Field>
              ) : null}
            </>
          ) : (
            <>
              <Callout>{t('import.cronitorHelp')}</Callout>
              <Field label={t('import.export')} help={t('import.exportHelp')} error={errors.content}>
                <textarea
                  name="content"
                  value={content}
                  onChange={(e) => setContent(e.target.value)}
                  rows={8}
                  spellCheck={false}
                  autoComplete="off"
                  placeholder={'jobs:\n  nightly-backup:\n    schedule: "0 2 * * *"\n    timezone: Europe/Paris'}
                  className={cn(control, 'min-h-32 py-2 font-mono text-[0.8125rem] leading-relaxed sm:text-xs')}
                />
              </Field>
              <label className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg border border-border bg-surface px-2.5 text-13 font-medium text-fg transition-colors duration-150 hover:bg-surface-2 has-focus-visible:outline-2 has-focus-visible:outline-focus pointer-coarse:min-h-11">
                <FileUp className="size-4" aria-hidden="true" />
                {t('import.upload')}
                <input type="file" accept=".json,.yml,.yaml,application/json,application/yaml,text/yaml" className="sr-only" onChange={(event) => void upload(event)} />
              </label>
            </>
          )}
          {teams && teams.length > 1 ? (
            <Field label={t('import.team')} error={errors.team}>
              <Select name="team" value={team ?? ''} onChange={(e) => setTeam(e.target.value ? Number(e.target.value) : undefined)}>
                <option value="">{t('import.teamPick')}</option>
                {teams.map((option) => (
                  <option key={option.id} value={option.id}>
                    {option.name}
                  </option>
                ))}
              </Select>
            </Field>
          ) : null}
          {preview.isError ? <InlineError>{errorMessage(preview.error, t)}</InlineError> : null}
        </form>
      )}
    </Dialog>
  )
}
