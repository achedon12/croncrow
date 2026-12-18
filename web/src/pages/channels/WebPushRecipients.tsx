import { useI18n } from '../../i18n/useI18n'
import { useUsers } from '../../lib/queries'
import { Checkbox, Field, Select } from '../../components/ui/Form'
import { InlineError } from '../../components/ui/States'
import { errorMessage } from '../../lib/errors'

interface WebPushRecipientsProps {
  /** Chosen people only (true) or every subscribed browser. */
  chosen: boolean
  onChosen: (chosen: boolean) => void
  users: number[]
  onUsers: (users: number[]) => void
  error?: string
}

/** Who a web push channel notifies: every browser with notifications on, or chosen people's. */
export function WebPushRecipients({ chosen, onChosen, users, onUsers, error }: WebPushRecipientsProps) {
  const { t } = useI18n()
  const accounts = useUsers(chosen)
  return (
    <div className="space-y-3">
      <Field label={t('channels.webpushRecipients')} help={t('channels.webpushHelp')}>
        <Select name="recipients" value={chosen ? 'chosen' : 'everyone'} onChange={(event) => onChosen(event.target.value === 'chosen')}>
          <option value="everyone">{t('channels.webpushEveryone')}</option>
          <option value="chosen">{t('channels.webpushChosen')}</option>
        </Select>
      </Field>
      {chosen ? (
        <fieldset>
          <legend className="sr-only">{t('channels.webpushChosen')}</legend>
          {accounts.isError ? <InlineError>{errorMessage(accounts.error, t)}</InlineError> : null}
          <div className="grid gap-2 sm:grid-cols-2">
            {accounts.data?.map((user, index) => (
              <Checkbox
                key={user.id}
                name={index === 0 ? 'users' : undefined}
                label={<span className="block truncate">{user.email}</span>}
                checked={users.includes(user.id)}
                onChange={(event) => onUsers(event.target.checked ? [...users, user.id] : users.filter((id) => id !== user.id))}
              />
            ))}
          </div>
          {error ? <p className="mt-1.5 text-[0.8125rem] font-medium text-danger">{error}</p> : null}
        </fieldset>
      ) : null}
    </div>
  )
}
