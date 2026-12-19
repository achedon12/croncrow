import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { errorMessage } from '../../lib/errors'
import { useTeamsWith } from '../../lib/session'
import { GITLAB_DEFAULT_URL, GITLAB_INTERVAL, GITLAB_TOKEN, gitlabApi, gitlabKeys, parseBaseURL, parseProject, type GitLabProject, type GitLabProjectInput } from '../../lib/gitlab'
import { useI18n } from '../../i18n/useI18n'
import { Dialog } from '../../components/ui/Dialog'
import { Button } from '../../components/ui/Button'
import { Field, Input, Select } from '../../components/ui/Form'
import { InlineError } from '../../components/ui/States'
import { GitLabMark } from '../../components/ui/GitLabMark'

/** Adds a GitLab project, or edits one (`project` given). */
export function GitLabProjectForm({ open, onClose, project }: { open: boolean; onClose: () => void; project?: GitLabProject }) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const teams = useTeamsWith('admin')
  const [baseURL, setBaseURL] = useState(project?.base_url ?? GITLAB_DEFAULT_URL)
  const [path, setPath] = useState(project?.path ?? '')
  const [token, setToken] = useState('')
  const [every, setEvery] = useState(String((project?.interval_seconds ?? GITLAB_INTERVAL.default) / 60))
  const [team, setTeam] = useState(String(project?.team_id ?? teams[0]?.id ?? ''))
  const [errors, setErrors] = useState<Record<string, string>>({})

  const save = useMutation({
    mutationFn: (body: GitLabProjectInput) => (project ? gitlabApi.update(project.id, body) : gitlabApi.create(body)),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: gitlabKeys.all })
      void queryClient.invalidateQueries({ queryKey: ['jobs'] })
      onClose()
    },
  })

  const base = parseBaseURL(baseURL)
  const parsed = parseProject(path, base ?? '')
  // An address of another GitLab pasted as the project sets the GitLab too.
  const effectiveBase = parsed?.base ?? base
  // The token was given for one GitLab and project: another takes a new one.
  const moved = Boolean(
    project && effectiveBase && parsed && (effectiveBase.toLowerCase() !== project.base_url.toLowerCase() || parsed.path.toLowerCase() !== project.path.toLowerCase()),
  )

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const found: Record<string, string> = {}
    const body: GitLabProjectInput = {}
    if (!effectiveBase) found.base_url = t('gitlab.baseUrlInvalid')
    else body.base_url = effectiveBase
    if (!path.trim()) found.path = t('channels.required')
    else if (!parsed) found.path = t('gitlab.projectInvalid')
    else body.path = parsed.path
    const value = token.trim()
    if (value) {
      if (!GITLAB_TOKEN.test(value)) found.token = t('gitlab.tokenInvalid')
      else body.token = value
    } else if (!project || moved) found.token = moved ? t('gitlab.tokenForMove') : t('channels.required')
    const minutes = Number(every)
    const range = { min: GITLAB_INTERVAL.min / 60, max: GITLAB_INTERVAL.max / 60 }
    if (!Number.isInteger(minutes) || minutes < range.min || minutes > range.max) found.interval = t('settings.range', range)
    else body.interval_seconds = minutes * 60
    if (teams.length > 1 && team) body.team_id = Number(team)
    setErrors(found)
    const first = Object.keys(found)[0]
    if (first) {
      event.currentTarget.querySelector<HTMLElement>(`[name="${first}"]`)?.focus()
      return
    }
    // Unchanged address and path are left out: only a token goes with a change of them.
    if (project && !moved) {
      delete body.base_url
      delete body.path
    }
    save.mutate(body)
  }

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={project ? t('gitlab.edit') : t('gitlab.add')}
      description={project ? undefined : t('gitlab.addLead')}
      icon={<GitLabMark className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="gitlab-project-form" variant="primary" loading={save.isPending}>
            {project ? t('common.save') : t('gitlab.create')}
          </Button>
        </>
      }
    >
      <form id="gitlab-project-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('gitlab.baseUrl')} help={t('gitlab.baseUrlHelp')} error={errors.base_url}>
          <Input
            name="base_url"
            type="url"
            value={baseURL}
            onChange={(e) => setBaseURL(e.target.value)}
            placeholder={GITLAB_DEFAULT_URL}
            autoComplete="off"
            spellCheck={false}
            translate="no"
            required
          />
        </Field>
        <Field label={t('gitlab.project')} help={t('gitlab.projectHelp')} error={errors.path}>
          <Input
            name="path"
            value={path}
            onChange={(e) => setPath(e.target.value)}
            placeholder="acme/backups"
            autoComplete="off"
            spellCheck={false}
            translate="no"
            required
          />
        </Field>
        <Field label={t('gitlab.token')} help={project && !moved ? t('gitlab.tokenKeep', { hint: project.token_hint }) : t('gitlab.tokenHelp')} error={errors.token}>
          <Input
            name="token"
            type="password"
            value={token}
            onChange={(e) => setToken(e.target.value)}
            placeholder={project ? project.token_hint : 'glpat-…'}
            autoComplete="off"
            spellCheck={false}
            translate="no"
          />
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field
            label={
              <>
                {t('github.interval')} <span className="font-normal text-fg-3">({t('job.minutes')})</span>
              </>
            }
            help={t('gitlab.intervalHelp')}
            error={errors.interval}
          >
            <Input
              name="interval"
              type="number"
              inputMode="numeric"
              min={GITLAB_INTERVAL.min / 60}
              max={GITLAB_INTERVAL.max / 60}
              value={every}
              onChange={(e) => setEvery(e.target.value)}
              className="tabular w-28"
            />
          </Field>
          {teams.length > 1 ? (
            <Field label={t('github.team')} help={project ? t('gitlab.teamHelp') : undefined}>
              <Select name="team" value={team} onChange={(e) => setTeam(e.target.value)}>
                {teams.map((option) => (
                  <option key={option.id} value={option.id}>
                    {option.name}
                  </option>
                ))}
              </Select>
            </Field>
          ) : null}
        </div>
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}
