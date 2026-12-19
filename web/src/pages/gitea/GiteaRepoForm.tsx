import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { errorMessage } from '../../lib/errors'
import { useTeamsWith } from '../../lib/session'
import { GITEA_INTERVAL, GITEA_TOKEN, giteaApi, giteaKeys, parseBaseURL, parseRepo, type GiteaFlavour, type GiteaRepo, type GiteaRepoInput } from '../../lib/gitea'
import { useI18n } from '../../i18n/useI18n'
import { Dialog } from '../../components/ui/Dialog'
import { Button } from '../../components/ui/Button'
import { Field, Input, Select } from '../../components/ui/Form'
import { InlineError } from '../../components/ui/States'
import { GiteaMark } from '../../components/ui/GiteaMark'

/** Adds a Gitea or Forgejo repository, or edits one (`repo` given). */
export function GiteaRepoForm({ open, onClose, repo }: { open: boolean; onClose: () => void; repo?: GiteaRepo }) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const teams = useTeamsWith('admin')
  const [baseURL, setBaseURL] = useState(repo?.base_url ?? '')
  const [flavour, setFlavour] = useState<GiteaFlavour>(repo?.flavour ?? 'gitea')
  const [repository, setRepository] = useState(repo?.full_name ?? '')
  const [token, setToken] = useState('')
  const [every, setEvery] = useState(String((repo?.interval_seconds ?? GITEA_INTERVAL.default) / 60))
  const [team, setTeam] = useState(String(repo?.team_id ?? teams[0]?.id ?? ''))
  const [errors, setErrors] = useState<Record<string, string>>({})

  const save = useMutation({
    mutationFn: (body: GiteaRepoInput) => (repo ? giteaApi.update(repo.id, body) : giteaApi.create(body)),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: giteaKeys.all })
      void queryClient.invalidateQueries({ queryKey: ['jobs'] })
      onClose()
    },
  })

  const base = parseBaseURL(baseURL)
  const parsed = parseRepo(repository, base ?? '')
  // An address on another forge pasted as the repository sets the forge too.
  const effectiveBase = parsed?.base ?? base
  // The token was given for one forge and repository: another takes a new one.
  const moved = Boolean(
    repo &&
      effectiveBase &&
      parsed &&
      (effectiveBase.toLowerCase() !== repo.base_url.toLowerCase() || `${parsed.owner}/${parsed.name}`.toLowerCase() !== repo.full_name.toLowerCase()),
  )

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const found: Record<string, string> = {}
    const body: GiteaRepoInput = { flavour }
    if (!effectiveBase) found.base_url = baseURL.trim() || parsed?.base ? t('gitea.baseUrlInvalid') : t('channels.required')
    else body.base_url = effectiveBase
    if (!repository.trim()) found.repository = t('channels.required')
    else if (!parsed) found.repository = t('gitea.repositoryInvalid')
    else Object.assign(body, { owner: parsed.owner, name: parsed.name })
    const value = token.trim()
    if (value) {
      if (!GITEA_TOKEN.test(value)) found.token = t('gitea.tokenInvalid')
      else body.token = value
    } else if (!repo || moved) found.token = moved ? t('gitea.tokenForMove') : t('channels.required')
    const minutes = Number(every)
    const range = { min: GITEA_INTERVAL.min / 60, max: GITEA_INTERVAL.max / 60 }
    if (!Number.isInteger(minutes) || minutes < range.min || minutes > range.max) found.interval = t('settings.range', range)
    else body.interval_seconds = minutes * 60
    if (teams.length > 1 && team) body.team_id = Number(team)
    setErrors(found)
    const first = Object.keys(found)[0]
    if (first) {
      event.currentTarget.querySelector<HTMLElement>(`[name="${first}"]`)?.focus()
      return
    }
    // Unchanged forge and repository are left out: only a token goes with a change of them.
    if (repo && !moved) {
      delete body.base_url
      delete body.owner
      delete body.name
    }
    save.mutate(body)
  }

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={repo ? t('gitea.edit') : t('gitea.add')}
      description={repo ? undefined : t('gitea.addLead')}
      icon={<GiteaMark className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="gitea-repo-form" variant="primary" loading={save.isPending}>
            {repo ? t('common.save') : t('gitea.create')}
          </Button>
        </>
      }
    >
      <form id="gitea-repo-form" onSubmit={submit} className="space-y-4" noValidate>
        <div className="grid gap-4 sm:grid-cols-[1fr_auto]">
          <Field label={t('gitea.baseUrl')} help={t('gitea.baseUrlHelp')} error={errors.base_url}>
            <Input
              name="base_url"
              type="url"
              value={baseURL}
              onChange={(e) => setBaseURL(e.target.value)}
              placeholder="https://codeberg.org"
              autoComplete="off"
              spellCheck={false}
              translate="no"
              required
            />
          </Field>
          <Field label={t('gitea.flavour')}>
            <Select name="flavour" value={flavour} onChange={(e) => setFlavour(e.target.value as GiteaFlavour)}>
              <option value="gitea">Gitea</option>
              <option value="forgejo">Forgejo</option>
            </Select>
          </Field>
        </div>
        <Field label={t('gitea.repository')} help={t('gitea.repositoryHelp')} error={errors.repository}>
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
        <Field label={t('gitea.token')} help={repo && !moved ? t('gitea.tokenKeep', { hint: repo.token_hint }) : t('gitea.tokenHelp')} error={errors.token}>
          <Input
            name="token"
            type="password"
            value={token}
            onChange={(e) => setToken(e.target.value)}
            placeholder={repo ? repo.token_hint : undefined}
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
            help={t('gitea.intervalHelp')}
            error={errors.interval}
          >
            <Input
              name="interval"
              type="number"
              inputMode="numeric"
              min={GITEA_INTERVAL.min / 60}
              max={GITEA_INTERVAL.max / 60}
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
