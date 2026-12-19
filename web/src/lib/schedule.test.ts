import { describe, expect, it } from 'vitest'
import { humanizeSchedule } from './schedule'

describe('humanizeSchedule', () => {
  it.each([
    ['30 3 * * *', 'Every day at 03:30', 'Tous les jours à 03:30'],
    ['*/5 * * * *', 'Every 5 minutes', 'Toutes les 5 minutes'],
    ['0 4 * * 0', 'At 04:00, only on Sunday', 'À 04:00, uniquement le dimanche'],
    ['@daily', 'Every day at 00:00', 'Tous les jours à 00:00'],
    ['@reboot', 'At system startup', 'Au démarrage du système'],
  ])('describes the cron expression %s', (expression, en, fr) => {
    expect(humanizeSchedule(expression, 'cron', 'en')).toBe(en)
    expect(humanizeSchedule(expression, 'cron', 'fr')).toBe(fr)
  })

  it('describes launchd schedules: a cron expression, an interval, or several expressions', () => {
    expect(humanizeSchedule('30 2 * * *', 'launchd', 'en')).toBe('Every day at 02:30')
    expect(humanizeSchedule('@every 1h', 'launchd', 'en')).toBe(humanizeSchedule('@every 1h', 'schtask', 'en'))
    expect(humanizeSchedule('@every 1h', 'launchd', 'en')).not.toBeNull()
    const both = humanizeSchedule('0 8 * * 1; 30 17 * * 5', 'launchd', 'en')
    expect(both).toContain(humanizeSchedule('0 8 * * 1', 'cron', 'en'))
    expect(both).toContain(humanizeSchedule('30 17 * * 5', 'cron', 'en'))
    expect(humanizeSchedule('0 8 * * 1; nonsense', 'launchd', 'en')).toBeNull()
    expect(humanizeSchedule('30 2 * * *', 'launchd', 'ja')).not.toBeNull()
  })

  it('treats run-parts like cron', () => {
    expect(humanizeSchedule('25 6 * * *', 'run-parts', 'en')).toBe('Every day at 06:25')
    expect(humanizeSchedule('@daily', 'run-parts', 'fr')).toBe('Tous les jours à 00:00')
  })

  it('returns null for what it cannot describe', () => {
    expect(humanizeSchedule('not a schedule', 'cron', 'en')).toBeNull()
    expect(humanizeSchedule('61 * * * *', 'cron', 'en')).toBeNull()
    expect(humanizeSchedule('', 'cron', 'en')).toBeNull()
    expect(humanizeSchedule('*-*-* 03:30 extra', 'timer', 'en')).toBeNull()
  })

  it('starts cron weeks on Sunday and systemd weeks on Monday', () => {
    expect(humanizeSchedule('@weekly', 'cron', 'en')).toBe('Once a week, on Sunday at 00:00')
    expect(humanizeSchedule('weekly', 'timer', 'en')).toBe('Once a week, on Monday at 00:00')
    expect(humanizeSchedule('weekly', 'timer', 'fr')).toBe('Une fois par semaine, le lundi à 00:00')
  })

  it('describes anacron periods', () => {
    expect(humanizeSchedule('1', 'anacron', 'en')).toBe('Once a day')
    expect(humanizeSchedule('7', 'anacron', 'en')).toBe('Once every 7 days')
    expect(humanizeSchedule('@monthly', 'anacron', 'fr')).toBe('Une fois par mois')
  })

  it.each([
    ['daily', 'Every day at 00:00'],
    ['weekly', 'Once a week, on Monday at 00:00'],
    ['*-*-* 06:00:00', 'Every day at 06:00'],
    ['*-*-* 6:00', 'Every day at 06:00'],
    ['OnCalendar=*-*-* 00,12:00:00', 'Every day at 00:00 and 12:00'],
    ['Mon..Fri *-*-* 07:00:00', 'Every Monday to Friday at 07:00'],
    ['Sat,Sun 10:00', 'Every Saturday and Sunday at 10:00'],
    ['*-*-01 04:00:00', 'On day 1 of every month at 04:00'],
    ['*:0/15', 'Every 15 minutes'],
    ['OnUnitActiveSec=1d', '1 day after the previous run'],
    ['OnBootSec=15min', '15 minutes after boot'],
  ])('describes the systemd timer %s', (spec, words) => {
    expect(humanizeSchedule(spec, 'timer', 'en')).toBe(words)
  })

  it('describes timers in French and joins several triggers', () => {
    expect(humanizeSchedule('Mon *-*-* 04:00:00', 'timer', 'fr')).toBe('Chaque lundi à 04:00')
    expect(humanizeSchedule('daily; OnBootSec=5min', 'timer', 'fr')).toBe('Tous les jours à 00:00\u00a0; 5 minutes après le démarrage')
  })

  it.each([
    ['en', 'Every day at 03:30', 'At 04:00, only on Sunday', 'Every Monday to Friday at 07:00', 'Once every 7 days'],
    ['fr', 'Tous les jours à 03:30', 'À 04:00, uniquement le dimanche', 'Du lundi au vendredi à 07:00', 'Une fois tous les 7 jours'],
    ['it', 'Ogni giorno alle 03:30', 'Alle 04:00, solo la domenica', 'Dal lunedì al venerdì alle 07:00', 'Una volta ogni 7 giorni'],
    ['es', 'Todos los días a las 03:30', 'A las 04:00, solo el domingo', 'De lunes a viernes a las 07:00', 'Una vez cada 7 días'],
    ['de', 'Täglich um 03:30', 'Um 04:00, nur sonntags', 'Montag bis Freitag um 07:00', 'Einmal alle 7 Tage'],
    ['pt', 'Todos os dias às 03:30', 'Às 04:00, somente aos domingos', 'De segunda-feira a sexta-feira às 07:00', 'Uma vez a cada 7 dias'],
    ['nl', 'Elke dag om 03:30', 'Om 04:00, alleen op zondag', 'Van maandag t/m vrijdag om 07:00', 'Eens per 7 dagen'],
    ['pl', 'Codziennie o 03:30', 'O 04:00, tylko w niedziele', 'Od poniedziałku do piątku o 07:00', 'Raz na 7 dni'],
    ['ja', '毎日 03:30', '日曜日のみ 04:00', '毎週月曜日〜金曜日 07:00', '7日に1回'],
  ] as const)('speaks %s', (locale, daily, sunday, weekdays, anacron) => {
    expect(humanizeSchedule('30 3 * * *', 'cron', locale)).toBe(daily)
    expect(humanizeSchedule('0 4 * * 0', 'cron', locale)).toBe(sunday)
    expect(humanizeSchedule('Mon..Fri *-*-* 07:00:00', 'timer', locale)).toBe(weekdays)
    expect(humanizeSchedule('7', 'anacron', locale)).toBe(anacron)
  })

  it('fixes cronstrue’s Polish and Japanese wording', () => {
    expect(humanizeSchedule('0 4 * * 1,3', 'cron', 'pl')).toBe('O 04:00, tylko w poniedziałki i środy')
    expect(humanizeSchedule('0 4 * * 6-0', 'cron', 'pl')).toBe('O 04:00, od soboty do niedzieli')
    expect(humanizeSchedule('0 */2 * * *', 'cron', 'pl')).toBe('O pełnej godzinie, co 2 godziny')
    expect(humanizeSchedule('*/5 * * * *', 'cron', 'pl')).toBe('Co 5 minut')
    expect(humanizeSchedule('*:0/2', 'timer', 'pl')).toBe('Co 2 minuty')
    expect(humanizeSchedule('Sat,Sun 10:00', 'timer', 'pl')).toBe('W soboty i niedziele o 10:00')
    expect(humanizeSchedule('0 4 * * 1,3', 'cron', 'ja')).toBe('月曜日と水曜日のみ 04:00')
    expect(humanizeSchedule('0 2 * * 1-5', 'cron', 'ja')).toBe('月曜日から金曜日まで 02:00')
    expect(humanizeSchedule('0 0 1 * *', 'cron', 'ja')).toBe('毎月1日 00:00')
    expect(humanizeSchedule('*/10 * * * *', 'cron', 'ja')).toBe('10分ごと')
    expect(humanizeSchedule('@every 6h', 'ofelia', 'ja')).toBe('6時間ごと')
    expect(humanizeSchedule('OnBootSec=15min', 'timer', 'ja')).toBe('起動から15分後')
  })

  it('reads the go-cron syntax of Kubernetes CronJobs and Ofelia', () => {
    expect(humanizeSchedule('30 2 * * *', 'k8s-cronjob', 'en')).toBe('Every day at 02:30')
    expect(humanizeSchedule('CRON_TZ=Europe/Paris 30 2 * * *', 'k8s-cronjob', 'en')).toBe('Every day at 02:30')
    expect(humanizeSchedule('@hourly', 'k8s-cronjob', 'fr')).toBe('Toutes les heures, à l’heure pile')
    // Seconds first; on the minute they add nothing.
    expect(humanizeSchedule('0 0 4 * * *', 'ofelia', 'en')).toBe('Every day at 04:00')
    expect(humanizeSchedule('0 30 2 * * ?', 'ofelia', 'en')).toBe('Every day at 02:30')
    expect(humanizeSchedule('*/10 * * * * *', 'ofelia', 'en')).toBe('Every 10 seconds')
  })

  it.each([
    ['@every 6h', 'Every 6 hours', 'Toutes les 6 heures', 'Alle 6 Stunden'],
    ['@every 1h30m', 'Every 90 minutes', 'Toutes les 90 minutes', 'Alle 90 Minuten'],
    ['@every 48h', 'Every 2 days', 'Tous les 2 jours', 'Alle 2 Tage'],
    ['@every 1m', 'Every minute', 'Toutes les minutes', 'Jede Minute'],
    ['@every 10s', 'Every 10 seconds', 'Toutes les 10 secondes', 'Alle 10 Sekunden'],
  ])('describes the interval %s', (expression, en, fr, de) => {
    // French puts a no-break space between a number and its unit.
    const text = (locale: 'en' | 'fr' | 'de') => humanizeSchedule(expression, 'ofelia', locale)?.replace(/\s/g, ' ')
    expect(text('en')).toBe(en)
    expect(text('fr')).toBe(fr)
    expect(text('de')).toBe(de)
  })

  it('gives up on what it cannot read', () => {
    expect(humanizeSchedule('@every 1.5h', 'ofelia', 'en')).toBeNull()
    expect(humanizeSchedule('@every', 'ofelia', 'en')).toBeNull()
    // A cron line keeps its 5 fields.
    expect(humanizeSchedule('0 0 4 * * *', 'cron', 'en')).toBeNull()
  })
})
