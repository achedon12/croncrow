import { useState, type ChangeEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Download, FileCode2, FileUp, Minus, PencilLine, Plus, SearchCheck } from 'lucide-react'
import { api, ConfigProblems } from '../../lib/api'
import { cn } from '../../lib/cn'
import { errorMessage } from '../../lib/errors'
import { useI18n } from '../../i18n/useI18n'
import type { ConfigAction, ConfigChange, ConfigResult } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Checkbox, Field, control } from '../../components/ui/Form'
import { Callout, InlineError } from '../../components/ui/States'
import { useToast } from '../../components/ui/toast-context'

/** The server's limit on a configuration file (docs/config-as-code.md). */
export const CONFIG_MAX = 1024 * 1024

const KIND_LABEL = {
  channel: 'config.kind.channel',
  escalation: 'config.kind.escalation',
  silence: 'config.kind.silence',
  host_tags: 'config.kind.hostTags',
  job_tags: 'config.kind.jobTags',
  retention: 'config.kind.retention',
  status_page: 'config.kind.statusPage',
  settings: 'config.kind.settings',
  runbook: 'runbooks.configKind',
} as const

const ACTION = {
  create: { icon: Plus, label: 'config.create', className: 'text-success' },
  update: { icon: PencilLine, label: 'config.update', className: 'text-warning' },
  delete: { icon: Minus, label: 'config.delete', className: 'text-danger' },
} as const satisfies Record<ConfigAction, unknown>

function shown(value: unknown): string {
  if (value === null || value === undefined) return '—'
  if (Array.isArray(value)) return value.length ? value.map(String).join(', ') : '[]'
  if (typeof value === 'object') return JSON.stringify(value)
  return value === '' ? '""' : String(value)
}

function ChangeItem({ change }: { change: ConfigChange }) {
  const { t } = useI18n()
  const action = ACTION[change.action]
  const Icon = action.icon
  const kind = KIND_LABEL[change.kind as keyof typeof KIND_LABEL]
  return (
    <li className="px-4 py-2.5 sm:px-5">
      <p className="flex items-center gap-2 text-sm">
        <Icon className={cn('size-4 shrink-0', action.className)} aria-hidden="true" />
        <span className="sr-only">{t(action.label)}</span>
        <span className="text-fg-3">{kind ? t(kind) : change.kind}</span>
        <span className="min-w-0 truncate font-medium text-fg" translate="no">
          {change.key}
        </span>
      </p>
      {change.fields?.length ? (
        <dl className="mt-1.5 space-y-1 pl-6 text-xs">
          {change.fields.map((field) => (
            <div key={field.field} className="flex flex-wrap gap-x-2">
              <dt className="font-mono text-fg-2" translate="no">
                {field.field}
              </dt>
              <dd className="min-w-0 break-all text-fg-3" translate="no">
                {field.secret ? (
                  t('config.secretChanged')
                ) : (
                  <>
                    <del className="text-danger">{shown(field.old)}</del> → <ins className="text-success no-underline">{shown(field.new)}</ins>
                  </>
                )}
              </dd>
            </div>
          ))}
        </dl>
      ) : null}
    </li>
  )
}

function Diff({ result }: { result: ConfigResult }) {
  const { t } = useI18n()
  return (
    <div className="rounded-lg border border-border">
      <p className="border-b border-border px-4 py-2.5 text-13 text-fg-2 sm:px-5" data-testid="config-summary">
        {t('config.summary', { created: result.created, updated: result.updated, deleted: result.deleted, unchanged: result.unchanged })}
      </p>
      {result.changes.length ? (
        <ul className="divide-y divide-border" aria-label={t('config.changes')}>
          {result.changes.map((change) => (
            <ChangeItem key={`${change.kind}:${change.key}:${change.action}`} change={change} />
          ))}
        </ul>
      ) : (
        <p className="px-4 py-3 text-sm text-fg-3 sm:px-5">{t('config.noChanges')}</p>
      )}
    </div>
  )
}

/** Configuration as code: export the server's configuration, check a file against it, apply it. */
export function ConfigPanel() {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [yaml, setYaml] = useState('')
  const [prune, setPrune] = useState(false)
  const [tooBig, setTooBig] = useState(false)
  const [confirming, setConfirming] = useState(false)
  // The file and mode the shown diff is for: Apply sends exactly those.
  const [checked, setChecked] = useState<{ yaml: string; prune: boolean; result: ConfigResult } | null>(null)

  const check = useMutation({
    mutationFn: () => api.importConfig(yaml, true, prune),
    onSuccess: (result) => setChecked({ yaml, prune, result }),
    onError: () => setChecked(null),
  })
  const apply = useMutation({
    mutationFn: (file: { yaml: string; prune: boolean }) => api.importConfig(file.yaml, false, file.prune),
    onSuccess: (result) => {
      setConfirming(false)
      setChecked(null)
      void queryClient.invalidateQueries()
      toast.show(t('config.applied', { created: result.created, updated: result.updated, deleted: result.deleted }), 'success')
    },
  })

  const edit = (value: string) => {
    setYaml(value)
    setTooBig(new Blob([value]).size > CONFIG_MAX)
    setChecked(null)
    check.reset()
    apply.reset()
  }
  const upload = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    event.target.value = ''
    if (!file) return
    if (file.size > CONFIG_MAX) {
      setTooBig(true)
      return
    }
    edit(await file.text())
  }
  const problems = (error: unknown) => (error instanceof ConfigProblems ? error.problems : null)
  const checkProblems = problems(check.error)
  const applyError = apply.isError ? (problems(apply.error)?.join('\n') ?? errorMessage(apply.error, t)) : null

  return (
    <Panel
      id="config"
      title={t('config.title')}
      description={t('config.lead')}
      icon={<FileCode2 className="size-4" aria-hidden="true" />}
      actions={
        <a
          href={api.configExportUrl}
          download="croncrow.yml"
          className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-border bg-surface px-2.5 text-13 font-medium text-fg transition-colors duration-150 hover:bg-surface-2 pointer-coarse:min-h-11"
        >
          <Download className="size-4" aria-hidden="true" />
          {t('config.export')}
        </a>
      }
    >
      <div className="space-y-4">
        <Callout>{t('config.secrets')}</Callout>
        <Field label={t('config.file')} help={t('config.fileHelp')} error={tooBig ? t('config.tooBig') : null}>
          <textarea
            name="config"
            value={yaml}
            onChange={(event) => edit(event.target.value)}
            placeholder={'version: 1\nchannels:\n  - name: ops\n    type: slack\n    events: [failure, missed]\n    config:\n      url: ${CRONCROW_CFG_OPS_URL}'}
            rows={12}
            spellCheck={false}
            autoComplete="off"
            className={cn(control, 'min-h-40 py-2 font-mono text-[0.8125rem] leading-relaxed sm:text-xs')}
          />
        </Field>
        <div className="flex flex-wrap items-center gap-3">
          <label className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg border border-border bg-surface px-2.5 text-13 font-medium text-fg transition-colors duration-150 hover:bg-surface-2 has-focus-visible:outline-2 has-focus-visible:outline-focus pointer-coarse:min-h-11">
            <FileUp className="size-4" aria-hidden="true" />
            {t('config.upload')}
            <input type="file" accept=".yml,.yaml,application/yaml,text/yaml" className="sr-only" onChange={(event) => void upload(event)} />
          </label>
          <Checkbox name="prune" label={t('config.prune')} checked={prune} onChange={(event) => {
            setPrune(event.target.checked)
            setChecked(null)
          }} />
          <Button
            variant="primary"
            onClick={() => check.mutate()}
            loading={check.isPending}
            disabled={!yaml.trim() || tooBig}
            icon={<SearchCheck className="size-4" aria-hidden="true" />}
          >
            {t('config.check')}
          </Button>
        </div>
        {prune ? <Callout tone="warning">{t('config.pruneHelp')}</Callout> : null}

        <div aria-live="polite" className="space-y-4">
          {check.isError ? (
            checkProblems ? (
              <div role="alert" className="rounded-lg border border-danger/40 bg-danger-soft px-4 py-3 text-sm text-danger">
                <p className="font-medium">{t('config.problems')}</p>
                <ul className="mt-1.5 list-disc space-y-0.5 pl-5 font-mono text-xs" translate="no">
                  {checkProblems.map((problem) => (
                    <li key={problem}>{problem}</li>
                  ))}
                </ul>
              </div>
            ) : (
              <InlineError>{errorMessage(check.error, t)}</InlineError>
            )
          ) : null}
          {checked ? (
            <>
              <Diff result={checked.result} />
              {checked.result.changes.length ? (
                <div className="flex justify-end">
                  <Button variant={checked.result.deleted ? 'danger' : 'primary'} onClick={() => setConfirming(true)}>
                    {t('config.apply')}
                  </Button>
                </div>
              ) : null}
            </>
          ) : null}
        </div>
      </div>
      <ConfirmDialog
        open={confirming && checked !== null}
        title={t('config.applyTitle')}
        body={
          checked
            ? t('config.applyBody', { created: checked.result.created, updated: checked.result.updated, deleted: checked.result.deleted })
            : ''
        }
        confirmLabel={t('config.apply')}
        danger={Boolean(checked?.result.deleted)}
        onConfirm={() => checked && apply.mutate({ yaml: checked.yaml, prune: checked.prune })}
        onClose={() => {
          setConfirming(false)
          apply.reset()
        }}
        pending={apply.isPending}
        error={applyError}
      />
    </Panel>
  )
}
