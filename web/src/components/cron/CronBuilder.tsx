import { useMemo, useState } from 'react'
import { Wand2 } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { CRON_FIELDS, type CronFieldName } from '../../lib/cron'
import { builderFields, readField, switchMode, writeField, type FieldPart, type PartMode } from '../../lib/cronBuilder'
import { Panel } from '../ui/Card'
import { Button } from '../ui/Button'
import { Input, Select } from '../ui/Form'

const MODES: PartMode[] = ['every', 'step', 'at', 'between', 'list', 'custom']
const FIRST: Record<CronFieldName, number> = { second: 0, minute: 0, hour: 0, day_of_month: 1, month: 1, day_of_week: 0 }

/** Common schedules, one click away. */
const PRESETS: { expression: string; label: 'cron.preset.hourly' | 'cron.preset.daily' | 'cron.preset.weekly' | 'cron.preset.monthly' | 'cron.preset.every15' | 'cron.preset.weekdays' | 'cron.preset.reboot' }[] = [
  { expression: '*/15 * * * *', label: 'cron.preset.every15' },
  { expression: '@hourly', label: 'cron.preset.hourly' },
  { expression: '@daily', label: 'cron.preset.daily' },
  { expression: '0 9 * * 1-5', label: 'cron.preset.weekdays' },
  { expression: '@weekly', label: 'cron.preset.weekly' },
  { expression: '@monthly', label: 'cron.preset.monthly' },
  { expression: '@reboot', label: 'cron.preset.reboot' },
]

const dayName = (day: number, locale: string) =>
  new Intl.DateTimeFormat(locale, { weekday: 'long', timeZone: 'UTC' }).format(Date.UTC(2000, 0, 2 + day))

function FieldControl({ name, part, onChange }: { name: CronFieldName; part: FieldPart; onChange: (part: FieldPart) => void }) {
  const { t } = useI18n()
  const label = t(`cron.field.${name}`)
  const input = (key: 'a' | 'b' | 'text', aria: string, wide = false) => (
    <div className={wide ? 'min-w-0 flex-1' : 'w-20'}>
      <Input
        aria-label={aria}
        value={part[key]}
        onChange={(event) => onChange({ ...part, [key]: event.target.value })}
        className="font-mono"
        autoComplete="off"
        spellCheck={false}
        translate="no"
      />
    </div>
  )
  return (
    <div className="grid gap-2 sm:grid-cols-[9rem_11rem_minmax(0,1fr)] sm:items-center">
      <span className="text-13 font-medium text-fg">{label}</span>
      <Select aria-label={t('cron.builder.mode', { field: label })} value={part.mode} onChange={(event) => onChange(switchMode(part, event.target.value as PartMode, FIRST[name]))}>
        {MODES.map((mode) => (
          <option key={mode} value={mode}>
            {t(`cron.mode.${mode}`)}
          </option>
        ))}
      </Select>
      <div className="flex min-w-0 flex-wrap items-center gap-2 text-13 text-fg-3">
        {part.mode === 'every' ? <span>{t(`cron.all.${name}`)}</span> : null}
        {part.mode === 'step' ? (
          <>
            {t('cron.builder.every')} {input('a', t('cron.builder.stepOf', { field: label }))}
          </>
        ) : null}
        {part.mode === 'at' ? input('a', t('cron.builder.valueOf', { field: label })) : null}
        {part.mode === 'between' ? (
          <>
            {input('a', t('cron.builder.fromOf', { field: label }))}
            <span aria-hidden="true">–</span>
            {input('b', t('cron.builder.toOf', { field: label }))}
          </>
        ) : null}
        {part.mode === 'list' || part.mode === 'custom' ? input('text', t('cron.builder.textOf', { field: label }), true) : null}
      </div>
    </div>
  )
}

/** "Weekly on … at …": a day and a time. */
function WeeklyAt({ onPick }: { onPick: (expression: string) => void }) {
  const { t, locale } = useI18n()
  const [day, setDay] = useState('1')
  const [time, setTime] = useState('09:00')
  const days = useMemo(() => [1, 2, 3, 4, 5, 6, 0].map((d) => ({ value: String(d), label: dayName(d, locale) })), [locale])
  const [h, m] = time.split(':').map(Number)
  const valid = Number.isInteger(h) && Number.isInteger(m)
  return (
    <div className="flex flex-wrap items-center gap-2 text-13 text-fg-2">
      <span>{t('cron.builder.weeklyOn')}</span>
      <Select aria-label={t('cron.builder.weekday')} value={day} onChange={(event) => setDay(event.target.value)} wrapperClassName="w-40">
        {days.map((d) => (
          <option key={d.value} value={d.value}>
            {d.label}
          </option>
        ))}
      </Select>
      <span>{t('cron.builder.at')}</span>
      <div className="w-36">
        <Input type="time" aria-label={t('cron.builder.time')} value={time} onChange={(event) => setTime(event.target.value)} />
      </div>
      <Button size="sm" disabled={!valid} onClick={() => onPick(`${m} ${h} * * ${day}`)}>
        {t('cron.builder.use')}
      </Button>
    </div>
  )
}

/** Edits the five fields with simple controls, or starts from a preset; the expression follows. */
export function CronBuilder({ expression, onChange }: { expression: string; onChange: (expression: string) => void }) {
  const { t } = useI18n()
  // The controls keep their own state while they write the expression, so
  // a half-typed value ("*/") does not switch a field to another control.
  const [own, setOwn] = useState<{ expression: string; parts: FieldPart[] } | null>(null)
  const parts = own && own.expression === expression ? own.parts : builderFields(expression)?.map(readField)
  const update = (index: number, part: FieldPart) => {
    if (!parts) return
    const next = parts.map((p, i) => (i === index ? part : p))
    const written = next.map(writeField).join(' ')
    setOwn({ expression: written, parts: next })
    onChange(written)
  }
  return (
    <Panel id="cron-builder" title={t('cron.builder.title')} description={t('cron.builder.lead')} icon={<Wand2 className="size-4" aria-hidden="true" />} level={3}>
      <div className="space-y-4">
        <div className="space-y-2">
          <p className="text-xs font-medium text-fg-3">{t('cron.builder.presets')}</p>
          <div className="flex flex-wrap gap-2">
            {PRESETS.map((preset) => (
              <Button key={preset.expression} size="sm" variant="secondary" onClick={() => onChange(preset.expression)} aria-pressed={expression.trim() === preset.expression}>
                {t(preset.label)}
              </Button>
            ))}
          </div>
          <WeeklyAt onPick={onChange} />
        </div>
        {parts ? (
          <fieldset className="space-y-2.5 border-t border-border pt-4">
            <legend className="sr-only">{t('cron.fields')}</legend>
            {CRON_FIELDS.map((name, index) => (
              <FieldControl key={name} name={name} part={parts[index]!} onChange={(part) => update(index, part)} />
            ))}
          </fieldset>
        ) : (
          <p className="border-t border-border pt-4 text-13 text-pretty text-fg-3">{t('cron.builder.unavailable')}</p>
        )}
      </div>
    </Panel>
  )
}
