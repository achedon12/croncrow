import { useState, type FormEvent } from 'react'
import { ClipboardPaste, KeyRound, Lock, Terminal } from 'lucide-react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { TeamPicker } from '../../components/teams/TeamPicker'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { isSshOff, SSH_INTERVAL, SSH_KEY_MAX, sshApi, sshKeys, useSshHosts, type SshHost, type SshHostInput } from '../../lib/ssh'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { Dialog } from '../../components/ui/Dialog'
import { Button } from '../../components/ui/Button'
import { Field, Input, Segmented, control } from '../../components/ui/Form'
import { InlineError } from '../../components/ui/States'
import { SshOffNotice } from './SshOffNotice'

type KeyMode = 'generate' | 'paste' | 'keep'

const ADDRESS = /^[A-Za-z0-9.:-]{1,253}$/
const USERNAME = /^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$/

/** Adds an SSH host, or edits one (`host` given). */
export function SshHostForm({ open, onClose, host, onSaved }: { open: boolean; onClose: () => void; host?: SshHost; onSaved?: (host: SshHost) => void }) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  // Tells whether the server has CRONCROW_SECRET_KEY before anything is typed.
  const list = useSshHosts(open && !host)
  const off = isSshOff(list.error)
  const [address, setAddress] = useState(host?.address ?? '')
  const [port, setPort] = useState(String(host?.port ?? 22))
  const [username, setUsername] = useState(host?.username ?? 'croncrow')
  const [every, setEvery] = useState(String((host?.interval_seconds ?? SSH_INTERVAL.default) / 60))
  const [mode, setMode] = useState<KeyMode>(host ? 'keep' : 'generate')
  const [privateKey, setPrivateKey] = useState('')
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [team, setTeam] = useState<number | undefined>(undefined)

  const save = useMutation({
    mutationFn: (body: SshHostInput) => (host ? sshApi.update(host.id, body) : sshApi.create(body)),
    onSuccess: (saved) => {
      queryClient.setQueryData(sshKeys.host(saved.id), saved)
      void queryClient.invalidateQueries({ queryKey: sshKeys.all })
      void queryClient.invalidateQueries({ queryKey: keys.hosts })
      onSaved?.(saved)
      onClose()
    },
  })

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const found: Record<string, string> = {}
    const body: SshHostInput = { address: address.trim(), username: username.trim() }
    if (!body.address) found.address = t('channels.required')
    else if (!ADDRESS.test(body.address) || body.address.startsWith('-')) found.address = t('ssh.addressInvalid')
    const p = Number(port)
    if (!Number.isInteger(p) || p < 1 || p > 65535) found.port = t('settings.range', { min: 1, max: 65535 })
    else body.port = p
    if (!USERNAME.test(body.username ?? '')) found.username = t('ssh.usernameInvalid')
    const minutes = Number(every)
    const range = { min: SSH_INTERVAL.min / 60, max: SSH_INTERVAL.max / 60 }
    if (!Number.isInteger(minutes) || minutes < range.min || minutes > range.max) found.interval = t('settings.range', range)
    else body.interval_seconds = minutes * 60
    if (mode === 'generate') body.generate_key = true
    if (mode === 'paste') {
      if (!privateKey.trim()) found.private_key = t('channels.required')
      else if (!privateKey.includes('PRIVATE KEY-----')) found.private_key = t('ssh.keyInvalid')
      else body.private_key = privateKey
    }
    setErrors(found)
    const first = Object.keys(found)[0]
    if (first) {
      event.currentTarget.querySelector<HTMLElement>(`[name="${first}"]`)?.focus()
      return
    }
    if (!host && team !== undefined) body.team_id = team
    save.mutate(body)
  }

  const modes = [
    { value: 'generate' as const, label: t('ssh.keyGenerate'), icon: KeyRound },
    { value: 'paste' as const, label: t('ssh.keyPaste'), icon: ClipboardPaste },
    ...(host ? [{ value: 'keep' as const, label: t('ssh.keyKeep'), icon: Lock }] : []),
  ]

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={host ? t('ssh.edit') : t('ssh.add')}
      description={host ? undefined : t('ssh.addLead')}
      icon={<Terminal className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="ssh-host-form" variant="primary" loading={save.isPending} disabled={off}>
            {host ? t('common.save') : t('ssh.create')}
          </Button>
        </>
      }
    >
      {off ? (
        <SshOffNotice />
      ) : (
        <form id="ssh-host-form" onSubmit={submit} className="space-y-4" noValidate>
          {host ? null : <TeamPicker value={team} onChange={setTeam} need="admin" />}
          <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_7rem]">
            <Field label={t('ssh.address')} help={t('ssh.addressHelp')} error={errors.address}>
              <Input
                name="address"
                value={address}
                onChange={(e) => setAddress(e.target.value)}
                placeholder="nas.example.com"
                autoComplete="off"
                spellCheck={false}
                translate="no"
                required
              />
            </Field>
            <Field label={t('ssh.port')} error={errors.port}>
              <Input name="port" type="number" inputMode="numeric" min={1} max={65535} value={port} onChange={(e) => setPort(e.target.value)} className="tabular" />
            </Field>
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('ssh.username')} help={t('ssh.usernameHelp')} error={errors.username}>
              <Input name="username" value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off" spellCheck={false} translate="no" />
            </Field>
            <Field
              label={
                <>
                  {t('ssh.interval')} <span className="font-normal text-fg-3">({t('job.minutes')})</span>
                </>
              }
              error={errors.interval}
            >
              <Input
                name="interval"
                type="number"
                inputMode="numeric"
                min={SSH_INTERVAL.min / 60}
                max={SSH_INTERVAL.max / 60}
                value={every}
                onChange={(e) => setEvery(e.target.value)}
                className="tabular w-28"
              />
            </Field>
          </div>
          <fieldset className="space-y-3">
            <legend className="mb-2 text-13 font-medium text-fg">{t('ssh.key')}</legend>
            <Segmented<KeyMode> label={t('ssh.key')} value={mode} onChange={setMode} className="flex w-full [&>button]:flex-1" options={modes} />
            {mode === 'generate' ? <p className="text-xs leading-relaxed text-fg-3">{t('ssh.keyGenerateHelp')}</p> : null}
            {mode === 'keep' ? <p className="text-xs leading-relaxed text-fg-3">{t('ssh.keyKeepHelp')}</p> : null}
            {mode === 'paste' ? (
              <Field label={t('ssh.privateKey')} help={t('ssh.privateKeyHelp')} error={errors.private_key}>
                <textarea
                  name="private_key"
                  value={privateKey}
                  onChange={(e) => setPrivateKey(e.target.value)}
                  rows={6}
                  maxLength={SSH_KEY_MAX}
                  spellCheck={false}
                  autoComplete="off"
                  placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                  className={cn(control, 'py-2 font-mono text-[0.8125rem] leading-relaxed sm:text-xs')}
                />
              </Field>
            ) : null}
          </fieldset>
          {host && (address.trim() !== host.address || Number(port) !== host.port) ? (
            <p className="text-xs leading-relaxed text-warning">{t('ssh.moveWarning')}</p>
          ) : null}
          {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
        </form>
      )}
    </Dialog>
  )
}
