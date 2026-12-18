import type { ReactNode } from 'react'
import { TriangleAlert } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { Button } from './Button'
import { Dialog } from './Dialog'
import { InlineError } from './States'

interface ConfirmDialogProps {
  open: boolean
  title: ReactNode
  body: ReactNode
  confirmLabel: string
  onConfirm: () => void
  onClose: () => void
  pending?: boolean
  danger?: boolean
  error?: string | null
  children?: ReactNode
  size?: 'sm' | 'md'
}

export function ConfirmDialog({
  open,
  title,
  body,
  confirmLabel,
  onConfirm,
  onClose,
  pending,
  danger = true,
  error,
  children,
  size = 'sm',
}: ConfirmDialogProps) {
  const { t } = useI18n()
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={title}
      description={body}
      alert={danger}
      size={size}
      icon={
        danger ? (
          <span className="grid size-9 place-items-center rounded-full bg-danger-soft text-danger">
            <TriangleAlert className="size-[1.125rem]" aria-hidden="true" />
          </span>
        ) : null
      }
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button variant={danger ? 'danger' : 'primary'} loading={pending} onClick={onConfirm}>
            {confirmLabel}
          </Button>
        </>
      }
    >
      {children || error ? (
        <div className="space-y-3">
          {children}
          {error ? <InlineError>{error}</InlineError> : null}
        </div>
      ) : null}
    </Dialog>
  )
}
