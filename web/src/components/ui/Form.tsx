import {
  cloneElement,
  forwardRef,
  isValidElement,
  useId,
  useRef,
  type InputHTMLAttributes,
  type KeyboardEvent,
  type ReactElement,
  type ReactNode,
  type SelectHTMLAttributes,
} from 'react'
import { Check, ChevronDown, type LucideIcon } from 'lucide-react'
import { cn } from '../../lib/cn'

// 16 px text on phones so iOS doesn't zoom into a focused field.
export const control =
  'block w-full rounded-lg border border-border-strong bg-surface px-3 text-base text-fg shadow-xs placeholder:text-fg-3 transition-[border-color,box-shadow] duration-150 hover:border-fg-3/60 focus-visible:border-focus focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-focus/20 disabled:cursor-not-allowed disabled:opacity-60 aria-invalid:border-danger aria-invalid:focus-visible:ring-danger/20 sm:text-sm'

interface FieldProps {
  label: ReactNode
  help?: ReactNode
  error?: ReactNode
  optional?: string
  className?: string
  children: ReactElement<{ id?: string; 'aria-describedby'?: string; 'aria-invalid'?: boolean }>
}

/** Label, control, help and inline error, wired together with ids. */
export function Field({ label, help, error, optional, className, children }: FieldProps) {
  const id = useId()
  const helpId = `${id}-help`
  const errorId = `${id}-error`
  const describedBy = [help ? helpId : null, error ? errorId : null].filter(Boolean).join(' ') || undefined
  const child = isValidElement(children)
    ? cloneElement(children, { id, 'aria-describedby': describedBy, 'aria-invalid': error ? true : undefined })
    : children
  return (
    <div className={cn('space-y-1.5', className)}>
      <label htmlFor={id} className="flex items-baseline gap-1.5 text-13 font-medium text-fg">
        {label}
        {optional ? <span className="text-xs font-normal text-fg-3">{optional}</span> : null}
      </label>
      {child}
      {help ? (
        <p id={helpId} className="text-xs leading-relaxed text-fg-3">
          {help}
        </p>
      ) : null}
      {error ? (
        <p id={errorId} className="text-xs font-medium text-danger">
          {error}
        </p>
      ) : null}
    </div>
  )
}

/**
 * Buttons beside fields in a row aligned to the top (items-start): the
 * blank line stands for the fields' label, so the buttons line up with the
 * controls whatever the help text below them.
 */
export function FieldActions({ children }: { children: ReactNode }) {
  return (
    <div className="space-y-1.5">
      <span className="block text-13 font-medium" aria-hidden="true">
        {'\u00a0'}
      </span>
      <div className="flex flex-wrap gap-3">{children}</div>
    </div>
  )
}

export const Input = forwardRef<HTMLInputElement, InputHTMLAttributes<HTMLInputElement>>(function Input({ className, ...props }, ref) {
  return <input ref={ref} className={cn(control, 'h-10 sm:h-9 pointer-coarse:h-11', className)} {...props} />
})

export const Select = forwardRef<HTMLSelectElement, SelectHTMLAttributes<HTMLSelectElement> & { wrapperClassName?: string }>(
  function Select({ className, wrapperClassName, children, ...props }, ref) {
    return (
      <div className={cn('relative', wrapperClassName)}>
        <select ref={ref} className={cn(control, 'h-10 appearance-none pr-9 sm:h-9 pointer-coarse:h-11', className)} {...props}>
          {children}
        </select>
        <ChevronDown className="pointer-events-none absolute right-2.5 top-1/2 size-4 -translate-y-1/2 text-fg-3" aria-hidden="true" />
      </div>
    )
  },
)

interface SwitchProps {
  checked: boolean
  onChange: (checked: boolean) => void
  label: ReactNode
  description?: ReactNode
  disabled?: boolean
  className?: string
}

/** An on/off switch with its label and description. */
export function Switch({ checked, onChange, label, description, disabled, className }: SwitchProps) {
  const id = useId()
  return (
    <div className={cn('flex items-start justify-between gap-4', className)}>
      <div className="min-w-0">
        <label htmlFor={id} className="text-sm font-medium text-fg">
          {label}
        </label>
        {description ? (
          <p id={`${id}-desc`} className="mt-0.5 text-13 text-fg-3">
            {description}
          </p>
        ) : null}
      </div>
      <button
        id={id}
        type="button"
        role="switch"
        aria-checked={checked}
        aria-describedby={description ? `${id}-desc` : undefined}
        disabled={disabled}
        onClick={() => onChange(!checked)}
        className={cn(
          'relative mt-0.5 inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors duration-150 disabled:cursor-not-allowed disabled:opacity-55 pointer-coarse:my-[-0.5rem] pointer-coarse:h-6 pointer-coarse:w-11',
          checked ? 'border-accent bg-accent' : 'border-border-strong bg-surface-3',
        )}
      >
        <span
          aria-hidden="true"
          className={cn(
            'inline-block size-3.5 rounded-full shadow-sm transition-transform duration-150 ease-out pointer-coarse:size-4.5',
            checked
              ? 'translate-x-[1.05rem] bg-accent-fg pointer-coarse:translate-x-[1.3rem]'
              : 'translate-x-[0.15rem] bg-surface ring-1 ring-border-strong',
          )}
        />
      </button>
    </div>
  )
}

interface CheckboxProps extends Omit<InputHTMLAttributes<HTMLInputElement>, 'type'> {
  label: ReactNode
  icon?: LucideIcon
}

/** A checkbox drawn as a selectable tile; the whole tile is the hit target. */
export function Checkbox({ label, className, icon: Icon, ...props }: CheckboxProps) {
  return (
    <label
      className={cn(
        'group flex min-h-10 cursor-pointer items-center gap-2.5 rounded-lg border border-border bg-surface px-3 py-2 text-sm text-fg transition-colors duration-150 hover:bg-surface-2 has-checked:border-accent has-checked:bg-accent-soft has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-focus pointer-coarse:min-h-11',
        className,
      )}
    >
      <input type="checkbox" className="peer sr-only" {...props} />
      <span
        aria-hidden="true"
        className="grid size-4 shrink-0 place-items-center rounded-[5px] border border-border-strong bg-surface text-accent-fg transition-colors peer-checked:border-accent peer-checked:bg-accent [&>svg]:opacity-0 peer-checked:[&>svg]:opacity-100"
      >
        <Check className="size-3" strokeWidth={3} />
      </span>
      {Icon ? <Icon className="size-4 shrink-0 text-fg-3" aria-hidden="true" /> : null}
      <span className="min-w-0">{label}</span>
    </label>
  )
}

interface SegmentedOption<T extends string> {
  value: T
  label: string
  icon?: LucideIcon
}

interface SegmentedProps<T extends string> {
  label: string
  value: T
  options: SegmentedOption<T>[]
  onChange: (value: T) => void
  className?: string
  /** Hide the words and keep the icons (the words stay as accessible names). */
  iconOnly?: boolean
  size?: 'sm' | 'md'
}

/** A radio group drawn as a segmented control, moved with the arrow keys. */
export function Segmented<T extends string>({ label, value, options, onChange, className, iconOnly, size = 'md' }: SegmentedProps<T>) {
  const group = useRef<HTMLDivElement>(null)
  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    const keys = ['ArrowRight', 'ArrowDown', 'ArrowLeft', 'ArrowUp']
    if (!keys.includes(event.key)) return
    event.preventDefault()
    const index = options.findIndex((o) => o.value === value)
    const step = event.key === 'ArrowRight' || event.key === 'ArrowDown' ? 1 : -1
    const next = (index + step + options.length) % options.length
    onChange(options[next]!.value)
    group.current?.querySelectorAll<HTMLButtonElement>('[role="radio"]')[next]?.focus()
  }
  return (
    <div
      ref={group}
      role="radiogroup"
      aria-label={label}
      className={cn('inline-flex rounded-lg border border-border bg-surface-2 p-0.5', className)}
    >
      {options.map(({ value: optionValue, label: optionLabel, icon: Icon }) => {
        const active = optionValue === value
        return (
          <button
            key={optionValue}
            type="button"
            role="radio"
            aria-checked={active}
            aria-label={iconOnly ? optionLabel : undefined}
            title={iconOnly ? optionLabel : undefined}
            tabIndex={active ? 0 : -1}
            onClick={() => onChange(optionValue)}
            onKeyDown={onKeyDown}
            className={cn(
              'inline-flex flex-1 items-center justify-center gap-1.5 rounded-md font-medium whitespace-nowrap transition-[background-color,color,box-shadow] duration-150 pointer-coarse:min-h-10',
              size === 'sm' ? 'h-7 px-2 text-xs' : 'h-8 px-3 text-13',
              active ? 'bg-surface text-fg shadow-sm ring-1 ring-border' : 'text-fg-3 hover:text-fg',
            )}
          >
            {Icon ? <Icon className="size-4 shrink-0" aria-hidden="true" /> : null}
            {iconOnly ? null : optionLabel}
          </button>
        )
      })}
    </div>
  )
}
