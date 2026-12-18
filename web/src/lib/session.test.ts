import { describe, expect, it } from 'vitest'
import { safeNext } from './session'

describe('safeNext', () => {
  it.each([
    ['/jobs', '/jobs'],
    ['/jobs/12?run=4#output', '/jobs/12?run=4#output'],
    ['/alerts?page=2', '/alerts?page=2'],
    ['/', '/'],
  ])('keeps the app path %s', (next, expected) => {
    expect(safeNext(next)).toBe(expected)
  })

  it.each([
    [null],
    [''],
    ['jobs'],
    ['//evil.example.com'],
    ['//evil.example.com/jobs'],
    ['/\\evil.example.com'],
    ['/jobs\\..\\x'],
    ['\\\\evil.example.com'],
    ['https://evil.example.com'],
    ['javascript:alert(1)'],
    ['/\tevil'],
    ['/\n/evil.example.com'],
    [' /jobs'],
  ])('sends %j to the overview', (next) => {
    expect(safeNext(next)).toBe('/')
  })
})
