import { describe, expect, it } from 'vitest'
import { render } from '@testing-library/react'
import { parseInline, parseMarkdown, safeHref, MAX_BLOCK_DEPTH, MAX_INLINE_DEPTH, type Block, type Inline } from './markdown'
import { Markdown } from '../components/markdown/Markdown'

/** The rendered HTML of a Markdown text. */
function html(source: string): string {
  const { container } = render(<Markdown source={source} />)
  return container.innerHTML
}

function dom(source: string): HTMLElement {
  return render(<Markdown source={source} />).container
}

/** A compact form of inline nodes: *em*, **strong**, `code`, [text](href). */
function show(nodes: Inline[]): string {
  return nodes
    .map((n) => {
      switch (n.type) {
        case 'text':
          return n.value
        case 'code':
          return '`' + n.value + '`'
        case 'em':
          return `<em>${show(n.children)}</em>`
        case 'strong':
          return `<strong>${show(n.children)}</strong>`
        case 'link':
          return `<a ${n.href}>${show(n.children)}</a>`
        case 'br':
          return '<br>'
      }
    })
    .join('')
}

function depth(blocks: Block[]): number {
  let max = 0
  for (const b of blocks) {
    if (b.type === 'quote') max = Math.max(max, 1 + depth(b.children))
    if (b.type === 'list') for (const item of b.items) max = Math.max(max, 1 + depth(item))
  }
  return max
}

function inlineDepth(nodes: Inline[]): number {
  let max = 0
  for (const n of nodes) if (n.type === 'em' || n.type === 'strong' || n.type === 'link') max = Math.max(max, 1 + inlineDepth(n.children))
  return max
}

describe('safeHref', () => {
  it('keeps web, mail and site links', () => {
    for (const ok of ['https://grafana.example.com/d/abc?x=1#y', 'http://10.0.0.1:3000/', 'HTTPS://EXAMPLE.COM', 'mailto:ops@example.com', '/jobs/12#runbook', '/incidents']) {
      expect(safeHref(ok)).toBe(ok)
    }
    expect(safeHref('  https://example.com  ')).toBe('https://example.com')
  })

  it('refuses every other scheme, however written', () => {
    for (const bad of [
      'javascript:alert(1)',
      'JaVaScRiPt:alert(1)',
      ' javascript:alert(1)',
      'java\tscript:alert(1)',
      'java\nscript:alert(1)',
      '\u0001javascript:alert(1)',
      'javascript&#58;alert(1)',
      '&#106;avascript:alert(1)',
      '&#x6A;avascript:alert(1)',
      'jav&#x09;ascript:alert(1)',
      'javascript%3Aalert(1)',
      'vbscript:msgbox(1)',
      'data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==',
      'DATA:text/html,<script>alert(1)</script>',
      'file:///etc/passwd',
      'ftp://example.com',
      '//evil.example.com/x',
      '/\\evil.example.com',
      '\\\\evil.example.com',
      'https://exa mple.com',
      'https://',
      'http:evil.example.com',
      'runbook.md',
      '#top',
      '',
      'https://example.com/\u0085',
      'https://' + 'a'.repeat(3000),
    ]) {
      expect(safeHref(bad), bad).toBeNull()
    }
  })
})

describe('parseInline', () => {
  it('reads emphasis, nested and mixed', () => {
    expect(show(parseInline('*a* _b_ **c** __d__'))).toBe('<em>a</em> <em>b</em> <strong>c</strong> <strong>d</strong>')
    expect(show(parseInline('***both***'))).toBe('<em><strong>both</strong></em>')
    expect(show(parseInline('**bold *and em* here**'))).toBe('<strong>bold <em>and em</em> here</strong>')
    expect(show(parseInline('*em **strong** em*'))).toBe('<em>em <strong>strong</strong> em</em>')
    expect(show(parseInline('snake_case_name and 2*3*4'))).toBe('snake_case_name and 2<em>3</em>4')
    expect(show(parseInline('* not em *'))).toBe('* not em *')
    expect(show(parseInline('**unclosed'))).toBe('**unclosed')
    expect(show(parseInline('*a **b* c**'))).toBe('<em>a <em><em>b</em> c</em></em>')
  })

  it('reads code spans, escapes and line breaks', () => {
    expect(show(parseInline('run `restic check --read-data` now'))).toBe('run `restic check --read-data` now')
    expect(show(parseInline('``a ` b``'))).toBe('`a ` b`')
    expect(show(parseInline('` a `'))).toBe('`a`')
    expect(show(parseInline('`*not em*`'))).toBe('`*not em*`')
    expect(show(parseInline('`unclosed'))).toBe('`unclosed')
    expect(show(parseInline('\\*not em\\* \\_ \\` \\\\'))).toBe('*not em* _ ` \\')
    expect(show(parseInline('one  \ntwo\\\nthree\nfour'))).toBe('one<br>two<br>three\nfour')
  })

  it('reads links and keeps only safe ones', () => {
    expect(show(parseInline('see [the dashboard](https://grafana.example.com/d/1 "Grafana")'))).toBe('see <a https://grafana.example.com/d/1>the dashboard</a>')
    expect(show(parseInline('[**bold** link](/jobs/3)'))).toBe('<a /jobs/3><strong>bold</strong> link</a>')
    expect(show(parseInline('[mail](mailto:dba@example.com)'))).toBe('<a mailto:dba@example.com>mail</a>')
    expect(show(parseInline('[x](<https://example.com/a b>)'))).toBe('x')
    expect(show(parseInline('[click](javascript:alert(1))'))).toBe('click)')
    expect(show(parseInline('[click](JaVaScRiPt:alert`1`)'))).toBe('click')
    expect(show(parseInline('[img](data:image/svg+xml;base64,AAAA)'))).toBe('img')
    expect(show(parseInline('![logo](https://example.com/logo.png)'))).toBe('<a https://example.com/logo.png>logo</a>')
    expect(show(parseInline('[not a link] (x)'))).toBe('[not a link] (x)')
    expect(show(parseInline('[[nested] [link](/a)](/b)'))).toBe('<a /b>[nested] [link](/a)</a>')
    expect(show(parseInline('<https://example.com/x> <ops@example.com> <script>'))).toBe(
      '<a https://example.com/x>https://example.com/x</a> <a mailto:ops@example.com>ops@example.com</a> <script>',
    )
    expect(show(parseInline('<javascript:alert(1)>'))).toBe('<javascript:alert(1)>')
    expect(show(parseInline('Logs: https://logs.example.com/q?a=1. Then (https://example.com/b).'))).toBe(
      'Logs: <a https://logs.example.com/q?a=1>https://logs.example.com/q?a=1</a>. Then (<a https://example.com/b>https://example.com/b</a>).',
    )
  })

  it('keeps raw HTML as text', () => {
    expect(show(parseInline('<b>bold</b> <img src=x onerror=alert(1)>'))).toBe('<b>bold</b> <img src=x onerror=alert(1)>')
  })
})

describe('parseMarkdown', () => {
  it('reads the blocks of a runbook', () => {
    const blocks = parseMarkdown(
      [
        '# Restore the database',
        '',
        'When **pg-backup** fails:',
        '',
        '1. Check the disk',
        '2. Run it again:',
        '   ```sh',
        '   sudo -u postgres pg-backup.sh',
        '   ```',
        '',
        '- one',
        '  - nested',
        '    - deeper',
        '',
        '> Call the DBA',
        '> on call',
        '',
        '---',
        '',
        '| Host | Port |',
        '| :--- | ---: |',
        '| db-1 | 5432 |',
        '',
        '    indented code',
        '',
        '## Closing ##',
      ].join('\n'),
    )
    expect(blocks.map((b) => b.type)).toEqual(['heading', 'paragraph', 'list', 'list', 'quote', 'rule', 'table', 'code', 'heading'])
    const ordered = blocks[2] as Extract<Block, { type: 'list' }>
    expect(ordered.ordered).toBe(true)
    expect(ordered.items[1]!.map((b) => b.type)).toEqual(['paragraph', 'code'])
    expect(ordered.items[1]![1]).toEqual({ type: 'code', lang: 'sh', value: 'sudo -u postgres pg-backup.sh' })
    expect(depth([blocks[3]!])).toBe(3)
    const table = blocks[6] as Extract<Block, { type: 'table' }>
    expect(table.align).toEqual(['left', 'right'])
    expect(table.rows).toHaveLength(1)
    expect(blocks[7]).toEqual({ type: 'code', lang: '', value: 'indented code' })
    expect(blocks[8]).toMatchObject({ type: 'heading', level: 2, children: [{ type: 'text', value: 'Closing' }] })
  })

  it('keeps an unclosed fence to the end, and its content as text', () => {
    expect(parseMarkdown('```\n<script>alert(1)</script>\n# not a heading')).toEqual([
      { type: 'code', lang: '', value: '<script>alert(1)</script>\n# not a heading' },
    ])
  })

  it('reads ordered lists from their first number, and loose lists', () => {
    const [list] = parseMarkdown('3. three\n4. four') as Extract<Block, { type: 'list' }>[]
    expect(list).toMatchObject({ ordered: true, start: 3, tight: true })
    const [loose] = parseMarkdown('- a\n\n- b') as Extract<Block, { type: 'list' }>[]
    expect(loose).toMatchObject({ tight: false })
    expect(loose!.items).toHaveLength(2)
  })

  it('bounds nesting', () => {
    const quotes = parseMarkdown('>'.repeat(5000) + ' deep')
    expect(depth(quotes)).toBeLessThanOrEqual(MAX_BLOCK_DEPTH + 1)
    const lists = parseMarkdown(Array.from({ length: 300 }, (_, i) => ' '.repeat(i * 2) + '- item').join('\n'))
    expect(depth(lists)).toBeLessThanOrEqual(MAX_BLOCK_DEPTH + 1)
    const inline = parseInline('*'.repeat(2000) + 'x' + '*'.repeat(2000))
    expect(inlineDepth(inline)).toBeLessThanOrEqual(MAX_INLINE_DEPTH)
    expect(show(inline)).toContain('x')
  })
})

describe('Markdown', () => {
  it('renders elements, never HTML from the text', () => {
    const container = dom('# Title\n\n<script>alert(1)</script>\n\n<img src=x onerror="alert(1)">\n\n<a href="javascript:alert(1)">x</a>')
    expect(container.querySelector('script, img, iframe')).toBeNull()
    expect(container.querySelector('a')).toBeNull()
    expect(container.textContent).toContain('<script>alert(1)</script>')
    expect(container.textContent).toContain('<img src=x onerror="alert(1)">')
    expect(container.querySelector('h3')?.textContent).toBe('Title')
  })

  it('renders safe links only, external ones in a new tab', () => {
    const container = dom(
      '[ext](https://example.com) [site](/jobs/1) [bad](javascript:alert(1)) [bad2](data:text/html,x) [bad3](&#106;avascript:alert(1)) [bad4](java\tscript:x)',
    )
    const links = [...container.querySelectorAll('a')]
    expect(links.map((a) => a.getAttribute('href'))).toEqual(['https://example.com', '/jobs/1'])
    expect(links[0]).toHaveAttribute('target', '_blank')
    expect(links[0]).toHaveAttribute('rel', 'noopener noreferrer')
    expect(links[1]).not.toHaveAttribute('target')
    for (const a of container.querySelectorAll('[href]')) expect(a.getAttribute('href')).toMatch(/^(https:|\/[^/])/)
    expect(html('x')).not.toMatch(/on\w+=/)
  })

  it('renders lists, code, quotes and tables', () => {
    const container = dom('1. one\n2. two\n\n```bash\necho "<b>"\n```\n\n> quoted\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n***\n')
    expect(container.querySelectorAll('ol > li')).toHaveLength(2)
    expect(container.querySelector('pre code')?.textContent).toBe('echo "<b>"')
    expect(container.querySelector('pre')).toHaveAttribute('data-lang', 'bash')
    expect(container.querySelector('blockquote')?.textContent).toBe('quoted')
    expect(container.querySelectorAll('th')).toHaveLength(2)
    expect(container.querySelectorAll('td')).toHaveLength(2)
    expect(container.querySelector('hr')).not.toBeNull()
  })

  it('starts headings below the page heading', () => {
    const container = render(<Markdown source={'# One\n###### Six'} headingOffset={1} />).container
    expect(container.querySelector('h2')?.textContent).toBe('One')
    expect(container.querySelector('h6')?.textContent).toBe('Six')
  })
})

describe('performance', () => {
  // Pathological inputs of the largest runbook (64 KB): each must parse in
  // about linear time, far below a second.
  const size = 64 * 1024
  const fill = (unit: string) => unit.repeat(Math.ceil(size / unit.length)).slice(0, size)
  const cases: Record<string, string> = {
    'emphasis openers': fill('*a'),
    'mixed delimiters': fill('*_'),
    'underscores in words': fill('a_b '),
    'unclosed brackets': fill('['),
    'brackets and parens': fill('[a]('),
    'links without end': fill('[a](x'),
    'nested brackets': '['.repeat(size / 2) + ']'.repeat(size / 2),
    backticks: fill('`a``'),
    'backtick runs': Array.from({ length: 300 }, (_, i) => '`'.repeat(i + 1) + 'x').join(''),
    'angle brackets': fill('<a'),
    'bare urls': fill('https://a.b/ '),
    'trailing spaces': ' '.repeat(size - 3) + 'x\ny',
    'spaces then hash': '# ' + ' '.repeat(size) + 'x',
    'escapes': fill('\\'),
    'quote markers': fill('> '),
    'list markers': fill('- '),
    'indented lists': Array.from({ length: 2000 }, (_, i) => ' '.repeat((i % 40) * 2) + '- x').join('\n'),
    'table pipes': '|' + fill('a|') + '\n|' + fill('-|'),
    'many lines': fill('a\n'),
    'fences': fill('```\n'),
  }
  for (const [name, source] of Object.entries(cases)) {
    it(name, () => {
      const start = performance.now()
      parseMarkdown(source)
      expect(performance.now() - start).toBeLessThan(1500)
    })
  }

  it('grows about linearly', () => {
    const time = (n: number) => {
      const source = '*a_ [b](`'.repeat(n)
      const start = performance.now()
      parseMarkdown(source)
      return performance.now() - start
    }
    time(1000)
    const small = Math.max(time(2000), 1)
    const large = time(16000)
    expect(large / small).toBeLessThan(40)
  })
})
