import { useId, useState, type KeyboardEvent } from 'react'
import { X } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { cn } from '../../lib/cn'
import { TAGS_MAX, TAG_MAX_LENGTH, isValidTag, normalizeTag } from '../../lib/filters'
import { control } from '../ui/Form'

interface TagInputProps {
  value: string[]
  onChange: (tags: string[]) => void
  /** Tags already in use, offered while typing. */
  suggestions?: string[]
  label: string
  help?: string
  name?: string
  disabled?: boolean
}

/**
 * A list of tags typed one by one: Enter, a comma or leaving the field adds
 * what was typed; Backspace in an empty field removes the last one.
 */
export function TagInput({ value, onChange, suggestions = [], label, help, name, disabled }: TagInputProps) {
  const { t } = useI18n()
  const id = useId()
  const [draft, setDraft] = useState('')
  const [error, setError] = useState<string | null>(null)
  const listId = `${id}-suggestions`
  const helpId = `${id}-help`
  const errorId = `${id}-error`

  const add = (text: string) => {
    const tag = normalizeTag(text.replace(/,/g, ''))
    if (!tag) return true
    if (!isValidTag(tag)) {
      setError(t('tags.invalid', { max: TAG_MAX_LENGTH }))
      return false
    }
    if (!value.includes(tag)) {
      if (value.length >= TAGS_MAX) {
        setError(t('tags.tooMany', { max: TAGS_MAX }))
        return false
      }
      onChange([...value, tag].sort())
    }
    setError(null)
    setDraft('')
    return true
  }

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'Enter' || event.key === ',') {
      event.preventDefault()
      add(draft)
    } else if (event.key === 'Backspace' && !draft && value.length) {
      onChange(value.slice(0, -1))
    }
  }

  const offered = suggestions.filter((tag) => !value.includes(tag))
  const describedBy = [help ? helpId : null, error ? errorId : null].filter(Boolean).join(' ') || undefined

  return (
    <div className="space-y-1.5">
      <label htmlFor={id} className="block text-13 font-medium text-fg">
        {label}
      </label>
      <div
        className={cn(
          control,
          'flex min-h-10 flex-wrap items-center gap-1 px-1.5 py-1 focus-within:border-focus focus-within:ring-3 focus-within:ring-focus/20 sm:min-h-9',
          error && 'border-danger',
        )}
      >
        {value.map((tag) => (
          <span key={tag} className="inline-flex h-6 items-center gap-0.5 rounded-md bg-surface-2 pl-1.5 font-mono text-xs text-fg-2" translate="no">
            {tag}
            <button
              type="button"
              disabled={disabled}
              onClick={() => onChange(value.filter((v) => v !== tag))}
              className="grid size-6 place-items-center rounded-md text-fg-3 hover:text-fg focus-visible:outline-2 focus-visible:outline-focus"
              aria-label={t('tags.remove', { tag })}
            >
              <X className="size-3" aria-hidden="true" />
            </button>
          </span>
        ))}
        <input
          id={id}
          name={name}
          value={draft}
          disabled={disabled}
          onChange={(event) => {
            setDraft(event.target.value)
            if (error) setError(null)
          }}
          onKeyDown={onKeyDown}
          onBlur={() => add(draft)}
          list={offered.length ? listId : undefined}
          placeholder={value.length ? undefined : t('tags.placeholder')}
          aria-describedby={describedBy}
          aria-invalid={error ? true : undefined}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          maxLength={TAG_MAX_LENGTH + 8}
          className="h-7 min-w-24 flex-1 bg-transparent px-1.5 font-mono text-base outline-none placeholder:font-sans placeholder:text-fg-3 sm:text-sm"
        />
        {offered.length ? (
          <datalist id={listId}>
            {offered.map((tag) => (
              <option key={tag} value={tag} />
            ))}
          </datalist>
        ) : null}
      </div>
      {help ? (
        <p id={helpId} className="text-xs leading-relaxed text-fg-3">
          {help}
        </p>
      ) : null}
      {error ? (
        <p id={errorId} role="alert" className="text-xs font-medium text-danger">
          {error}
        </p>
      ) : null}
    </div>
  )
}
