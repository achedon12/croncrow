import { describe, expect, it } from 'vitest'
import { snippetParts } from './snippet'

describe('snippetParts', () => {
  it('splits the marked words from the text', () => {
    expect(snippetParts('…the disk \u0002full\u0003 on \u0002db\u0003-1')).toEqual([
      { text: '…the disk ', mark: false },
      { text: 'full', mark: true },
      { text: ' on ', mark: false },
      { text: 'db', mark: true },
      { text: '-1', mark: false },
    ])
  })

  it('keeps markup as text and drops stray markers', () => {
    expect(snippetParts('<b>\u0003x\u0002<img src=x>')).toEqual([
      { text: '<b>x', mark: false },
      { text: '<img src=x>', mark: true },
    ])
    expect(snippetParts('')).toEqual([])
  })
})
