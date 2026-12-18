import { describe, expect, it } from 'vitest'
import { incidentFiltersToParams, parseIncidentFilters } from './incidents'

describe('incident filters', () => {
  it('defaults to the active incidents and ignores invalid values', () => {
    expect(parseIncidentFilters(new URLSearchParams(''))).toEqual({ status: 'active', page: 1 })
    expect(parseIncidentFilters(new URLSearchParams('status=nope&page=-2&tag=Bad Tag'))).toEqual({ status: 'active', page: 1 })
  })

  it('round-trips through the URL', () => {
    const filters = parseIncidentFilters(new URLSearchParams('status=resolved&q=backup&tag=prod&page=3'))
    expect(filters).toEqual({ status: 'resolved', q: 'backup', tag: 'prod', page: 3 })
    expect(incidentFiltersToParams(filters)).toEqual({ status: 'resolved', q: 'backup', tag: 'prod', page: '3' })
    expect(incidentFiltersToParams({ status: 'active', page: 1 })).toEqual({})
  })
})
