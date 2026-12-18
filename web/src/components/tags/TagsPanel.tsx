import { useState } from 'react'
import { Pencil, Tags } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { errorMessage } from '../../lib/errors'
import { useTags } from '../../lib/queries'
import { Panel } from '../ui/Card'
import { Button } from '../ui/Button'
import { InlineError } from '../ui/States'
import { TagChips } from './TagChips'
import { TagInput } from './TagInput'

interface TagsPanelProps {
  /** The tags set here. */
  tags: string[]
  /** Tags carried through the host (on a job's page). */
  inherited?: string[]
  /** What the tags apply to, for the help text. */
  kind: 'job' | 'host'
  /** Admins only: absent, the panel only shows the tags. */
  onSave?: (tags: string[]) => Promise<unknown>
}

/** A job's or a host's tags, and their editor for admins. */
export function TagsPanel({ tags, inherited = [], kind, onSave }: TagsPanelProps) {
  const { t } = useI18n()
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState(tags)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const known = useTags(editing)

  const start = () => {
    setDraft(tags)
    setError(null)
    setEditing(true)
  }
  const save = async () => {
    if (!onSave) return
    setSaving(true)
    setError(null)
    try {
      await onSave(draft)
      setEditing(false)
    } catch (err) {
      setError(err)
    } finally {
      setSaving(false)
    }
  }

  return (
    <Panel
      id="tags"
      title={t('tags.title')}
      icon={<Tags className="size-4" aria-hidden="true" />}
      actions={
        onSave && !editing ? (
          <Button size="xs" variant="ghost" onClick={start} icon={<Pencil className="size-3.5" aria-hidden="true" />}>
            {t('tags.edit')}
          </Button>
        ) : undefined
      }
    >
      {editing ? (
        <form
          className="space-y-3"
          noValidate
          onSubmit={(event) => {
            event.preventDefault()
            void save()
          }}
        >
          <TagInput
            label={kind === 'host' ? t('tags.hostLabel') : t('tags.jobLabel')}
            help={kind === 'host' ? t('tags.hostHelp') : t('tags.jobHelp')}
            value={draft}
            onChange={setDraft}
            suggestions={known.data?.map((c) => c.tag)}
            name="tags"
          />
          {inherited.length ? (
            <div className="flex flex-wrap items-center gap-1.5 text-xs text-fg-3">
              {t('tags.fromHostList')}
              <TagChips inherited={inherited} />
            </div>
          ) : null}
          {error ? <InlineError>{errorMessage(error, t)}</InlineError> : null}
          <div className="flex justify-end gap-2">
            <Button size="sm" onClick={() => setEditing(false)}>
              {t('common.cancel')}
            </Button>
            <Button size="sm" type="submit" variant="primary" loading={saving}>
              {t('common.save')}
            </Button>
          </div>
        </form>
      ) : tags.length || inherited.length ? (
        <TagChips tags={tags} inherited={inherited} link />
      ) : (
        <p className="text-13 text-fg-3">{t('tags.none')}</p>
      )}
    </Panel>
  )
}
