import { afterEach, describe, expect, it } from 'vitest'
import { MockDb, PRESET_KEY, mockPasswordHash, mockPasswordMatches } from './db'
import { DEMO_ACCOUNT } from './fixtures'

describe('mock passwords', () => {
  afterEach(() => localStorage.clear())

  it('keeps only a hash of each password', () => {
    const hash = mockPasswordHash(DEMO_ACCOUNT.password)
    expect(hash).toMatch(/^mock:[0-9a-f]{16}$/)
    expect(hash).toBe(mockPasswordHash(DEMO_ACCOUNT.password))
    expect(hash).not.toBe(mockPasswordHash('another password'))
    expect(mockPasswordHash('')).toBe('')
    expect(mockPasswordMatches(DEMO_ACCOUNT.password, hash)).toBe(true)
    expect(mockPasswordMatches('wrong password', hash)).toBe(false)
    expect(mockPasswordMatches('', '')).toBe(false)
    expect(mockPasswordMatches(undefined, hash)).toBe(false)
  })

  it('never saves a password in clear text to localStorage', () => {
    localStorage.setItem(PRESET_KEY, 'ready')
    const db = new MockDb({ persist: true })
    db.save()
    const saved = localStorage.getItem('croncrow.mock') ?? ''
    expect(saved).not.toBe('')
    expect(saved).not.toContain(DEMO_ACCOUNT.password)
    expect(saved).not.toContain('oncall-password')
    expect(db.state.passwordHash).toBe(mockPasswordHash(DEMO_ACCOUNT.password))
  })

  it('hashes the clear-text passwords of a state saved by an older demo', () => {
    const users = [{ id: 1, email: 'me@example.com', role: 'admin', password: 'an old password' }]
    localStorage.setItem('croncrow.mock', JSON.stringify({ setupDone: true, email: 'me@example.com', password: 'an old password', signedIn: true, users }))
    const db = new MockDb({ persist: true })
    expect(db.state.passwordHash).toBe(mockPasswordHash('an old password'))
    expect(db.state.users[0]?.passwordHash).toBe(mockPasswordHash('an old password'))
    expect(localStorage.getItem('croncrow.mock')).not.toContain('an old password')
  })
})
