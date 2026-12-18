import { useEffect, useRef, useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { Button, IconButton } from './Button'

async function writeClipboard(text: string) {
  if (navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(text)
    return
  }
  // Fallback for plain-HTTP deployments where the Clipboard API is unavailable.
  const area = document.createElement('textarea')
  area.value = text
  area.setAttribute('readonly', '')
  area.style.position = 'fixed'
  area.style.opacity = '0'
  document.body.appendChild(area)
  area.select()
  const ok = document.execCommand('copy')
  area.remove()
  if (!ok) throw new Error('copy failed')
}

interface CopyButtonProps {
  text: string | (() => string)
  label?: string
  iconOnly?: boolean
  size?: 'sm' | 'md'
  variant?: 'secondary' | 'ghost'
  className?: string
}

export function CopyButton({ text, label, iconOnly, size = 'sm', variant = 'secondary', className }: CopyButtonProps) {
  const { t } = useI18n()
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle')
  const timer = useRef<number | undefined>(undefined)
  useEffect(() => () => window.clearTimeout(timer.current), [])

  const copy = async () => {
    try {
      await writeClipboard(typeof text === 'function' ? text() : text)
      setState('copied')
    } catch {
      setState('failed')
    }
    window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => setState('idle'), 2000)
  }

  const name = label ?? t('common.copy')
  const feedback = state === 'copied' ? t('common.copied') : state === 'failed' ? t('common.copyFailed') : null
  const icon =
    state === 'copied' ? (
      <Check className="size-4 text-ok" aria-hidden="true" />
    ) : (
      <Copy className="size-4" aria-hidden="true" />
    )

  return (
    <>
      {iconOnly ? (
        <IconButton label={feedback ?? name} size={size} onClick={copy} className={className}>
          {icon}
        </IconButton>
      ) : (
        <Button size={size} variant={variant} onClick={copy} icon={icon} className={className}>
          {feedback ?? name}
        </Button>
      )}
      <span className="sr-only" aria-live="polite">
        {feedback ?? ''}
      </span>
    </>
  )
}
