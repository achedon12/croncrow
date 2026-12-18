import { describe, expect, it } from 'vitest'
import { activeFilterCount, isValidTag, jobFiltersToParams, normalizeTag, pageCount, parseJobFilters, parseTag, updateJobFilters } from './filters'

describe('job filters', () => {
  it('reads valid filters from the URL', () => {
    const filters = parseJobFilters(new URLSearchParams('host=3&type=timer&status=failing&q=%20backup%20&page=2'))
    expect(filters).toEqual({ host: 3, type: 'timer', status: 'failing', q: 'backup', page: 2 })
  })

  it('ignores invalid values', () => {
    const filters = parseJobFilters(new URLSearchParams('host=abc&type=nope&status=bad&page=-1&q=%20'))
    expect(filters).toEqual({ page: 1 })
  })

  it('writes a clean query string', () => {
    expect(jobFiltersToParams({ page: 1 }).toString()).toBe('')
    expect(jobFiltersToParams({ host: 2, status: 'missed', q: ' pg ', page: 3 }).toString()).toBe('host=2&status=missed&q=pg&page=3')
  })

  it('round-trips', () => {
    const filters = { host: 1, type: 'cron' as const, status: 'ok' as const, q: 'x', page: 4 }
    expect(parseJobFilters(jobFiltersToParams(filters))).toEqual(filters)
  })

  it('goes back to the first page and drops cleared filters on change', () => {
    const next = updateJobFilters({ host: 1, type: 'cron', page: 5 }, { type: undefined, status: 'failing' })
    expect(next).toEqual({ host: 1, status: 'failing', page: 1 })
  })

  it('counts active filters and pages', () => {
    expect(activeFilterCount({ page: 2 })).toBe(0)
    expect(activeFilterCount({ host: 1, q: 'a', page: 1 })).toBe(2)
    expect(pageCount(0, 25)).toBe(1)
    expect(pageCount(51, 25)).toBe(3)
  })

  it('reads and writes the tag filter', () => {
    expect(parseJobFilters(new URLSearchParams('tag=Backups&status=ok'))).toEqual({ tag: 'backups', status: 'ok', page: 1 })
    expect(parseJobFilters(new URLSearchParams('tag=two%20words'))).toEqual({ page: 1 })
    expect(parseJobFilters(new URLSearchParams('tag=-x'))).toEqual({ page: 1 })
    expect(jobFiltersToParams({ tag: 'db', status: 'failing', page: 1 }).toString()).toBe('status=failing&tag=db')
    expect(updateJobFilters({ tag: 'db', page: 3 }, { status: 'ok' })).toEqual({ tag: 'db', status: 'ok', page: 1 })
    expect(updateJobFilters({ tag: 'db', page: 1 }, { tag: undefined })).toEqual({ page: 1 })
    expect(activeFilterCount({ tag: 'db', page: 1 })).toBe(1)
  })
})

describe('tags', () => {
  it('validates like the server', () => {
    for (const tag of ['backups', 'db', 'project-x', 'eu_west', '2024', 'a'.repeat(32)]) expect(isValidTag(tag)).toBe(true)
    for (const tag of ['', 'Backups', '-x', '_x', 'a b', 'émoji', 'a,b', 'a'.repeat(33)]) expect(isValidTag(tag)).toBe(false)
  })

  it('normalizes what is typed', () => {
    expect(normalizeTag('  Nightly Backups ')).toBe('nightly-backups')
    expect(parseTag(new URLSearchParams('tag=%20WEB%20'))).toBe('web')
    expect(parseTag(new URLSearchParams(''))).toBeUndefined()
  })
})
