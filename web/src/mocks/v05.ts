// Demo data of the 0.5.0 features (two-factor authentication...).
import type { Heatmap, Passkey, Run, Trend, TrendPoint } from '../lib/types'

/** The two-factor state of the signed-in demo account. */
export interface MockTwoFactor {
  totp: boolean
  /** A secret being set up, until a first code. */
  pending: boolean
  passkeys: Passkey[]
  /** The unused recovery codes. */
  codes: string[]
  /** A password sign-in waiting for its second factor. */
  loginPending: boolean
}

export const initialTwoFactor = (): MockTwoFactor => ({ totp: false, pending: false, passkeys: [], codes: [], loginPending: false })

export const twoFactorEnabled = (tf: MockTwoFactor) => tf.totp || tf.passkeys.length > 0

/** The demo authenticator secret and its otpauth:// address. */
export const DEMO_TOTP_SECRET = 'JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP'
export const DEMO_TOTP_URL = 'otpauth://totp/Croncrow:demo@croncrow.dev?algorithm=SHA1&digits=6&issuer=Croncrow&period=30&secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP'

/** The real QR code of DEMO_TOTP_URL (any authenticator app reads it). */
export const DEMO_TOTP_QR = [
  '1111111001000110100101110100010001101100101111111',
  '1000001010101011100011101100110010011011101000001',
  '1011101001101000111101101101110100100001101011101',
  '1011101000001110100100001010001000110001001011101',
  '1011101010000010011100111111011111101100001011101',
  '1000001001100011001110100010001000110010001000001',
  '1111111010101010101010101010101010101010101111111',
  '0000000001100000100010100011100111110110100000000',
  '1010101000110001101110111110110110111110100010010',
  '0111110000010111111000011001100000001000010000111',
  '0000101011111101100011110011100000101101110000011',
  '1101000101101010000100010001100110010110000110010',
  '0111001001010111011110111001101110011110001010011',
  '1101000011001111111101010000010110001000000011101',
  '0001101001011001000111101001010011010000000110011',
  '1001100101000000101101001110010001000111001110001',
  '1111001110011000101111111110111010111010001110110',
  '0001000011111000011000101100010001010000000000010',
  '0110101000000011011100001100111010101110000010111',
  '1111110101111010100100011100000111001001000010010',
  '0111001000111101000100011111110110001010000111001',
  '1100000011001001001000011100110110001001000000011',
  '1000111110101000101100111110110010001001111111111',
  '0010100010110011111100100010111111000000100010001',
  '0110101010000100101100101010111111111011101011010',
  '0110100011010110110000100010000101000000100011011',
  '1001111110000011001101111111010111010000111111011',
  '0110010110001001000010110001101011011011101000011',
  '0110101000111110100010111011111111001100101111010',
  '0011000000011001101011010100000010010001001001011',
  '1110111100011110011000011111101010001000011100011',
  '0111100001010011011010110111001100100100110000001',
  '0010111101001001101101011001000100011010000101101',
  '0101010101110010010100000001101110101001110001000',
  '0010011000000000110100001111001100101010001100111',
  '1000010001101000010111000010011010101010101010010',
  '0101111110010010110011110011100111001100011000000',
  '0001110011101001001001100011100010000000101000011',
  '0100011111101111101111010110100010010101111100011',
  '0111000100011000011011110100100111001110011011011',
  '1110001010010100010000111110101111101010111111001',
  '0000000011010111101000100010100111000001100011011',
  '1111111000100101000000101010110110010001101010001',
  '1000001000001000100101100011111110001001100010001',
  '1011101011011011000110111111100111111011111110011',
  '1011101000011111110100101011000110010100010011010',
  '1011101011101100100110111001101100011101101111000',
  '1000001000000000110101001010010001001111000000010',
  '1111111010010000100011101010111011101101100011111',
]

/** Ten recovery codes like the server's: two groups of five, no 0/o, 1/l/i. */
export function newRecoveryCodes(): string[] {
  const alphabet = 'abcdefghjkmnpqrstuvwxyz23456789'
  const bytes = new Uint8Array(100)
  crypto.getRandomValues(bytes)
  return Array.from({ length: 10 }, (_, i) => {
    const chars = Array.from(bytes.slice(i * 10, i * 10 + 10), (b) => alphabet[b % alphabet.length])
    return `${chars.slice(0, 5).join('')}-${chars.slice(5).join('')}`
  })
}

/** The demo accepts any 6-digit code but 000000, which stands for a wrong one. */
export const validDemoCode = (code: string) => /^\d{6}$/.test(code.replace(/\s/g, '')) && code.replace(/\s/g, '') !== '000000'

const median = (values: number[]) => {
  const s = [...values].sort((a, b) => a - b)
  const n = s.length
  return n % 2 ? s[(n - 1) / 2]! : (s[n / 2 - 1]! + s[n / 2]!) / 2
}

/** The server's comparison of a value with the ones before it (median and median absolute deviation). */
export function anomaly(baseline: number[], v: number, floor: number): '' | 'high' | 'low' {
  if (baseline.length < 8) return ''
  const m = median(baseline)
  const spread = Math.max(1.4826 * median(baseline.map((b) => Math.abs(b - m))), m * 0.05)
  if (v > m + 4 * spread && v > m * 1.5 && v - m >= floor) return 'high'
  if (v < m - 4 * spread && v < m / 2 && m - v >= floor) return 'low'
  return ''
}

/** Builds a job's trend from its runs, oldest first, like GET /api/jobs/{id}/trends. */
export function buildTrend(runs: Run[], days: number, now: Date): Trend {
  const since = now.getTime() - days * 86_400_000
  const kept = runs
    .filter((r) => r.status !== 'running' && new Date(r.started_at).getTime() >= since)
    .sort((a, b) => a.started_at.localeCompare(b.started_at))
  const durs: number[] = []
  const sizes: number[] = []
  let anomalies = 0
  const points: TrendPoint[] = kept.map((r) => {
    let durationAnomaly: TrendPoint['duration_anomaly'] = ''
    let outputAnomaly: TrendPoint['output_anomaly'] = ''
    if (r.duration_ms !== null) {
      durationAnomaly = anomaly(durs.slice(-30), r.duration_ms, 1000)
      // A run compared when it ended keeps what was found then (0.8.0).
      if (r.expected_duration_ms != null) durationAnomaly = r.duration_anomaly === 'long' ? 'high' : r.duration_anomaly === 'short' ? 'low' : ''
      durs.push(r.duration_ms)
    }
    if (r.status !== 'missed') {
      outputAnomaly = anomaly(sizes.slice(-30), r.output_size, 512)
      sizes.push(r.output_size)
    }
    if (durationAnomaly || outputAnomaly) anomalies++
    return {
      run_id: r.id,
      started_at: r.started_at,
      status: r.status,
      duration_ms: r.duration_ms,
      output_bytes: r.output_size,
      duration_anomaly: durationAnomaly,
      output_anomaly: outputAnomaly,
      cpu_ms: r.cpu_user_ms != null || r.cpu_system_ms != null ? (r.cpu_user_ms ?? 0) + (r.cpu_system_ms ?? 0) : null,
      max_rss_bytes: r.max_rss_bytes ?? null,
      io_read_bytes: r.io_read_bytes ?? null,
      io_write_bytes: r.io_write_bytes ?? null,
    }
  })
  return {
    days,
    points,
    duration_median_ms: durs.length ? Math.round(median(durs)) : null,
    output_median_bytes: sizes.length ? Math.round(median(sizes)) : null,
    anomalies,
  }
}

/** A host's runs and failures by weekday (Monday first) and hour, in UTC. */
export function buildHeatmap(runs: Run[], days: number, now: Date): Heatmap {
  const since = now.getTime() - days * 86_400_000
  const grid = () => Array.from({ length: 7 }, () => Array<number>(24).fill(0))
  const out: Heatmap = { days, timezone: 'UTC', runs: grid(), failed: grid() }
  for (const r of runs) {
    const at = new Date(r.started_at)
    if (at.getTime() < since) continue
    const day = (at.getUTCDay() + 6) % 7
    out.runs[day]![at.getUTCHours()]! += 1
    if (r.status === 'failed' || r.status === 'missed') out.failed[day]![at.getUTCHours()]! += 1
  }
  return out
}
