import { describe, expect, it } from 'vitest'
import { crossings, groupsOf, layersOf, layoutGraph, orderLayers } from './chainGraph'

const links = (...pairs: [number, number][]) => pairs.map(([from, to]) => ({ from, to }))

describe('chains graph layout', () => {
  it('splits the jobs into connected groups, the largest first', () => {
    expect(groupsOf([1, 2, 3, 4, 5, 6], links([5, 6], [1, 2], [2, 3]))).toEqual([[1, 2, 3], [5, 6], [4]])
  })

  it('puts each job one column after the furthest job it follows', () => {
    // 1 → 2 → 3 and 1 → 3: 3 goes after 2, not next to it.
    const layer = layersOf([1, 2, 3, 4], links([1, 2], [2, 3], [1, 3], [4, 3]))
    expect(Object.fromEntries(layer)).toEqual({ 1: 0, 2: 1, 3: 2, 4: 0 })
  })

  it('ends on a loop, breaking it at its smallest job', () => {
    const layer = layersOf([1, 2, 3], links([1, 2], [2, 3], [3, 1]))
    expect(layer.size).toBe(3)
    expect(layer.get(1)).toBe(0)
    expect(layer.get(2)).toBe(1)
    expect(layer.get(3)).toBe(2)
    // A self-link and links to unknown jobs are ignored.
    expect(Object.fromEntries(layersOf([7], links([7, 7], [7, 99])))).toEqual({ 7: 0 })
  })

  it('orders the columns to cross fewer links', () => {
    // 1 → 4 and 2 → 3: drawn in id order they cross.
    const l = links([1, 4], [2, 3])
    expect(crossings([1, 2], [3, 4], l)).toBe(1)
    const ordered = orderLayers([[1, 2], [3, 4]], l)
    expect(crossings(ordered[0]!, ordered[1]!, l)).toBe(0)
  })

  it('lays out every group with every job once', () => {
    const groups = layoutGraph([10, 17, 19, 13, 26], links([10, 17], [17, 19], [13, 26]))
    expect(groups).toHaveLength(2)
    expect(groups[0]!.layers).toEqual([[10], [17], [19]])
    expect(groups[1]!.layers).toEqual([[13], [26]])
    expect(groups.flatMap((g) => g.layers.flat()).sort((a, b) => a - b)).toEqual([10, 13, 17, 19, 26])
  })
})
