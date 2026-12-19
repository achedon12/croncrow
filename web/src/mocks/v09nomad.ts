// Demo data of 0.9 Nomad periodic jobs: docker-1's agent also reads the
// periodic jobs of the Nomad cluster it is a client of.
import type { JobSeed } from './fixtures'

const DAY_MIN = 24 * 60

export const NOMAD_JOBS: JobSeed[] = [
  { id: 41, host_id: 6, label: 'nightly-invoices', type: 'nomad', source: 'billing/nightly-invoices', line: null, user: '', schedule: '0 30 1 * * * *', timezone: 'Europe/Paris', command: '/app/invoices --send', image: 'registry.example.com/acme/invoices:2.3.0', description: 'nightly-invoices', every: DAY_MIN, at: { h: 1, m: 30 }, status: 'ok', runSource: 'nomad', output: 'none', trackable: false, prohibit_overlap: true },
  { id: 42, host_id: 6, label: 'search-reindex', type: 'nomad', source: 'default/search-reindex', line: null, user: '', schedule: '*/30 * * * *', timezone: 'UTC', command: 'reindex --all', image: 'registry.example.com/acme/search:5.1.0', description: 'search-reindex', every: 30, offset: 0, status: 'ok', runSource: 'nomad', output: 'none', trackable: false, suspended: true },
]
