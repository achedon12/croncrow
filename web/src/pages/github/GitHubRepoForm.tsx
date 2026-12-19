import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { errorMessage } from '../../lib/errors'
import { useTeamsWith } from '../../lib/session'
import { GITHUB_INTERVAL, GITHUB_TOKEN, githubApi, githubKeys, parseRepository, type GitHubRepo, type GitHubRepoInput } from '../../lib/github'
import { useI18n } from '../../i18n/useI18n'
import { Dialog } from '../../components/ui/Dialog'
import { Button } from '../../components/ui/Button'
import { Field, Input, Select } from '../../components/ui/Form'
import { InlineError } from '../../components/ui/States'
import { GitHubMark } from '../../components/ui/GitHubMark'

/** Adds a GitHub repository, or edits one (`repo` given). */
export function GitHubRepoForm({ open, onClose, repo }: { open: boolean; onClose: () => void; repo?: GitHubRepo }) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const teams = useTeamsWith('admin')
  const [repository, setRepository] = useState(repo?.full_name ?? '')
  const [token, setToken] = useState('')
  const [every, setEvery] = useState(String((repo?.interval_seconds ?? GITHUB_INTERVAL.default) / 60))
  const [team, setTeam] = useState(String(repo?.team_id ?? teams[0]?.id ?? ''))
  const [errors, setErrors] = useState<Record<string, string>>({})

  const save = useMutation({
    mutationFn: (body: GitHubRepoInput) => (repo ? githubApi.update(repo.id, body) : githubApi.create(body)),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: githubKeys.all })
      void queryClient.invalidateQueries({ queryKey: ['jobs'] })
      onClose()
    },
  })

  const parsed = parseRepository(repository)
  // The token was given for one repository: another takes a new one.
  const moved = Boolean(repo && parsed && `${parsed.owner}/${parsed.name}`.toLowerCase() !== repo.full_name.toLowerCase())

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const found: Record<string, string> = {}
    const body: GitHubRepoInput = {}
    if (!repository.trim()) found.repository = t('channels.required')
    else if (!parsed) found.repository = t('github.repositoryInvalid')
    else Object.assign(body, parsed)
    const value = token.trim()
    if (value) {
      if (!GITHUB_TOKEN.test(value)) found.token = t('github.tokenInvalid')
      else body.token = value
    } else if (!repo || moved) found.token = moved ? t('github.tokenForMove') : t('channels.required')
    const minutes = Number(every)
    const range = { min: GITHUB_INTERVAL.min / 60, max: GITHUB_INTERVAL.max / 60 }
    if (!Number.isInteger(minutes) || minutes < range.min || minutes > range.max) found.interval = t('settings.range', range)
    else body.interval_seconds = minutes * 60
    if (teams.length > 1 && team) body.team_id = Number(team)
    setErrors(found)
    const first = Object.keys(found)[0]
    if (first) {
      event.currentTarget.querySelector<HTMLElement>(`[name="${first}"]`)?.focus()
      return
    }
    save.mutate(body)
  }

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={repo ? t('github.edit') : t('github.add')}
      description={repo ? undefined : t('github.addLead')}
      icon={<GitHubMark className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="github-repo-form" variant="primary" loading={save.isPending}>
            {repo ? t('common.save') : t('github.create')}
          </Button>
        </>
      }
    >
      <form id="github-repo-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('github.repository')} help={t('github.repositoryHelp')} error={errors.repository}>
          <Input
            name="repository"
            value={repository}
            onChange={(e) => setRepository(e.target.value)}
            placeholder="acme/backups"
            autoComplete="off"
            spellCheck={false}
            translate="no"
            required
          />
        </Field>
        <Field label={t('github.token')} help={repo && !moved ? t('github.tokenKeep', { hint: repo.token_hint }) : t('github.tokenHelp')} error={errors.token}>
          <Input
            name="token"
            type="password"
            value={token}
            onChange={(e) => setToken(e.target.value)}
            placeholder={repo ? repo.token_hint : 'github_pat_…'}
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
            help={t('github.intervalHelp')}
            error={errors.interval}
          >
            <Input
              name="interval"
              type="number"
              inputMode="numeric"
              min={GITHUB_INTERVAL.min / 60}
              max={GITHUB_INTERVAL.max / 60}
              value={every}
              onChange={(e) => setEvery(e.target.value)}
              className="tabular w-28"
            />
          </Field>
          {teams.length > 1 ? (
            <Field label={t('github.team')} help={repo ? t('github.teamHelp') : undefined}>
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
