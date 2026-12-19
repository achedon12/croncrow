import { useState, type ReactNode } from 'react'
import { CircleAlert, CircleCheck, Clock, Pencil, PlugZap, ShieldAlert, ShieldCheck, ShieldQuestion, Terminal, TriangleAlert } from 'lucide-react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useCan } from '../../lib/session'
import { isSshOff, sshApi, sshKeys, useSshHost, type SshHost, type SshHostStatus } from '../../lib/ssh'
import { useFormat } from '../../lib/useFormat'
import { useI18n } from '../../i18n/useI18n'
import { Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Callout, ErrorState, InlineError } from '../../components/ui/States'
import { CodeBox } from '../../components/ui/CodeBox'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { Skeleton } from '../../components/ui/Skeleton'
import type { Tone } from '../../components/ui/status'
import type { LucideIcon } from 'lucide-react'
import { SshHostForm } from './SshHostForm'
import { SshOffNotice } from './SshOffNotice'

const STATUS: Record<SshHostStatus, { tone: Tone; icon: LucideIcon }> = {
  ok: { tone: 'success', icon: CircleCheck },
  waiting: { tone: 'neutral', icon: Clock },
  new: { tone: 'neutral', icon: Clock },
  host_key_pending: { tone: 'warning', icon: ShieldQuestion },
  host_key_changed: { tone: 'danger', icon: ShieldAlert },
  error: { tone: 'danger', icon: CircleAlert },
}

function Item({ label, children, mono }: { label: string; children: ReactNode; mono?: boolean }) {
  return (
    <div className="min-w-0">
      <dt className="text-xs text-fg-3">{label}</dt>
      <dd className={mono ? 'mt-1 font-mono text-[0.8125rem] break-all text-fg' : 'mt-1 text-sm text-fg'}>{children}</dd>
    </div>
  )
}

/** How the server reaches an agentless host: status, host key, public key, interval. */
export function SshHostPanel({ hostId }: { hostId: number }) {
  const { t } = useI18n()
  const query = useSshHost(hostId)
  const isAdmin = useCan(query.data?.team_id, 'admin')
  const queryClient = useQueryClient()
  const { duration } = useFormat()
  const [editing, setEditing] = useState(0)
  const [confirmChanged, setConfirmChanged] = useState(false)

  const refresh = (host: SshHost) => {
    queryClient.setQueryData(sshKeys.host(host.id), host)
    void queryClient.invalidateQueries({ queryKey: keys.host(host.id) })
    void queryClient.invalidateQueries({ queryKey: keys.hosts })
  }
  const confirm = useMutation({
    mutationFn: (fingerprint: string) => sshApi.confirmHostKey(hostId, fingerprint),
    onSuccess: (host) => {
      setConfirmChanged(false)
      refresh(host)
    },
  })
  const test = useMutation({ mutationFn: () => sshApi.test(hostId), onSuccess: (result) => refresh(result.host) })

  const title = t('ssh.panel')
  const icon = <Terminal className="size-4" aria-hidden="true" />
  if (query.isPending)
    return (
      <Panel id="ssh-connection" title={title} icon={icon}>
        <Skeleton className="h-24" />
      </Panel>
    )
  if (query.isError)
    return (
      <Panel id="ssh-connection" title={title} icon={icon}>
        {isSshOff(query.error) ? <SshOffNotice /> : <ErrorState error={query.error} onRetry={() => query.refetch()} />}
      </Panel>
    )

  const h = query.data
  const status = STATUS[h.status]
  const pending = h.pending_host_key
  return (
    <Panel
      id="ssh-connection"
      title={title}
      icon={icon}
      actions={
        <>
          <Badge tone={status.tone} icon={status.icon}>
            {t(`ssh.status.${h.status}`)}
          </Badge>
          {isAdmin ? (
            <>
              <Button size="sm" icon={<PlugZap className="size-4" aria-hidden="true" />} loading={test.isPending} onClick={() => test.mutate()}>
                {t('ssh.test')}
              </Button>
              <Button size="sm" icon={<Pencil className="size-4" aria-hidden="true" />} onClick={() => setEditing(Date.now())}>
                {t('common.edit')}
              </Button>
            </>
          ) : null}
        </>
      }
    >
      <div className="space-y-4">
        {h.status === 'host_key_pending' ? (
          <Callout tone="warning" icon={ShieldQuestion}>
            <p className="font-medium">{t('ssh.pendingTitle')}</p>
            <p className="mt-1 text-fg-2">{t('ssh.pendingBody')}</p>
            <p className="mt-2 font-mono text-[0.8125rem] break-all" data-testid="pending-host-key" translate="no">
              {pending}
            </p>
            <div className="mt-2.5">
              <CodeBox text={'for f in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf "$f"; done'} />
            </div>
            {isAdmin ? (
              <Button
                className="mt-3"
                variant="primary"
                size="sm"
                icon={<ShieldCheck className="size-4" aria-hidden="true" />}
                loading={confirm.isPending}
                onClick={() => confirm.mutate(pending)}
              >
                {t('ssh.confirmKey')}
              </Button>
            ) : null}
          </Callout>
        ) : null}
        {h.status === 'host_key_changed' ? (
          <Callout tone="danger" icon={ShieldAlert} role="alert">
            <p className="font-medium">{t('ssh.changedTitle')}</p>
            <p className="mt-1 text-fg-2">{t('ssh.changedBody')}</p>
            <dl className="mt-2 grid gap-1 font-mono text-[0.8125rem] break-all" translate="no">
              <div>
                <dt className="inline font-sans text-fg-3">{t('ssh.changedWas')} </dt>
                <dd className="inline">{h.host_key}</dd>
              </div>
              <div>
                <dt className="inline font-sans text-fg-3">{t('ssh.changedNow')} </dt>
                <dd className="inline" data-testid="pending-host-key">
                  {pending}
                </dd>
              </div>
            </dl>
            {isAdmin ? (
              <Button className="mt-3" variant="danger" size="sm" icon={<ShieldCheck className="size-4" aria-hidden="true" />} onClick={() => setConfirmChanged(true)}>
                {t('ssh.confirmNewKey')}
              </Button>
            ) : null}
          </Callout>
        ) : null}
        {h.status === 'error' && h.last_error ? (
          <Callout tone="danger" role="alert">
            <p className="font-medium">{t('ssh.lastError')}</p>
            <p className="mt-1 font-mono text-[0.8125rem] break-all">{h.last_error}</p>
          </Callout>
        ) : null}
        {h.last_warning ? (
          <Callout tone="warning" icon={TriangleAlert}>
            <p className="font-medium">{t('ssh.lastWarning')}</p>
            <p className="mt-1 font-mono text-[0.8125rem] break-all">{h.last_warning}</p>
          </Callout>
        ) : null}
        {test.data ? (
          <p role="status" className={test.data.ok ? 'text-13 text-success' : 'text-13 text-danger'}>
            {test.data.ok ? t('ssh.testOk') : t('ssh.testFailed', { error: test.data.error ?? '' })}
          </p>
        ) : null}
        {test.isError ? <InlineError>{errorMessage(test.error, t)}</InlineError> : null}
        {confirm.isError && !confirmChanged ? <InlineError>{errorMessage(confirm.error, t)}</InlineError> : null}

        <dl className="grid grid-cols-2 gap-x-6 gap-y-4 sm:grid-cols-4">
          <Item label={t('ssh.connection')} mono>
            {h.username}@{h.address}
            {h.port !== 22 ? `:${h.port}` : ''}
          </Item>
          <Item label={t('ssh.interval')}>{duration(h.interval_seconds * 1000)}</Item>
          <Item label={t('ssh.lastPoll')}>{h.last_poll_at ? <RelativeTime value={h.last_poll_at} /> : t('common.never')}</Item>
          <Item label={t('ssh.lastSuccess')}>{h.last_success_at ? <RelativeTime value={h.last_success_at} /> : t('common.never')}</Item>
          <Item label={t('ssh.hostKey')} mono>
            {h.host_key || '—'}
          </Item>
          <Item label={t('ssh.keyFingerprint')} mono>
            {h.key_fingerprint}
          </Item>
        </dl>

        <div>
          <p className="mb-1.5 text-13 font-medium text-fg">{t('ssh.publicKey')}</p>
          <CodeBox text={h.public_key} prompt={false} testId="ssh-public-key" label={t('ssh.publicKey')} />
          <p className="mt-1.5 text-xs leading-relaxed text-fg-3">{t('ssh.publicKeyHelp')}</p>
        </div>
      </div>
      {editing ? <SshHostForm key={editing} open host={h} onClose={() => setEditing(0)} onSaved={refresh} /> : null}
      <ConfirmDialog
        open={confirmChanged}
        title={t('ssh.confirmNewKeyTitle')}
        body={t('ssh.confirmNewKeyBody', { fingerprint: pending })}
        confirmLabel={t('ssh.confirmNewKey')}
        onConfirm={() => confirm.mutate(pending)}
        onClose={() => setConfirmChanged(false)}
        pending={confirm.isPending}
        error={confirm.isError ? errorMessage(confirm.error, t) : null}
      />
    </Panel>
  )
}
