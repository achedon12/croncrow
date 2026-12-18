import { KeyRound } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { Callout } from '../../components/ui/States'
import { CodeBox } from '../../components/ui/CodeBox'

/** Why SSH hosts are unavailable: the server has no CRONCROW_SECRET_KEY. */
export function SshOffNotice() {
  const { t } = useI18n()
  return (
    <Callout tone="warning" icon={KeyRound} role="status">
      <p className="font-medium">{t('ssh.offTitle')}</p>
      <p className="mt-1 text-fg-2">{t('ssh.offBody')}</p>
      <div className="mt-2.5">
        <CodeBox text="openssl rand -base64 32" />
      </div>
    </Callout>
  )
}
