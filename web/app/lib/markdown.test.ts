import { describe, expect, it } from 'vitest'

import { parseInline, parseMarkdown } from './markdown'

const heading = (source: string) => parseMarkdown(source)[0]
const text = (value: string) => ({ kind: 'text', text: value })

describe('parseMarkdown', () => {
  it('reads the notes that GitHub writes', () => {
    const notes = [
      '<!-- Release notes generated using configuration in .github/release.yml at main -->',
      '',
      "## What's Changed",
      '* feat: add embeds by @ada in https://github.com/ada/ark/pull/6',
      '* fix: **do not** crash',
      '',
      '**Full Changelog**: https://github.com/ada/ark/compare/v1.0.0...v1.1.0',
    ].join('\r\n')

    expect(parseMarkdown(notes)).toEqual([
      { kind: 'heading', content: [text("What's Changed")] },
      {
        kind: 'list',
        ordered: false,
        start: 1,
        items: [
          [
            text('feat: add embeds by @ada in '),
            { kind: 'link', text: '#6', to: 'https://github.com/ada/ark/pull/6' },
          ],
          [text('fix: '), { kind: 'strong', text: 'do not' }, text(' crash')],
        ],
      },
      {
        kind: 'paragraph',
        content: [
          { kind: 'strong', text: 'Full Changelog' },
          text(': '),
          {
            kind: 'link',
            text: 'https://github.com/ada/ark/compare/v1.0.0...v1.1.0',
            to: 'https://github.com/ada/ark/compare/v1.0.0...v1.1.0',
          },
        ],
      },
    ])
  })

  it('keeps code as it is, also without an end', () => {
    expect(parseMarkdown('Run\n```sh\n# not a heading\n* nor a list\n```\nthen')).toEqual([
      { kind: 'paragraph', content: [text('Run')] },
      { kind: 'code', text: '# not a heading\n* nor a list' },
      { kind: 'paragraph', content: [text('then')] },
    ])
    expect(parseMarkdown('```\nopen')).toEqual([{ kind: 'code', text: 'open' }])
  })

  it('joins the lines of a paragraph, and tells lists apart', () => {
    expect(parseMarkdown('one\ntwo\n\n---\n1. a\n2) b\n- c')).toEqual([
      { kind: 'paragraph', content: [text('one two')] },
      { kind: 'list', ordered: true, start: 1, items: [[text('a')], [text('b')]] },
      { kind: 'list', ordered: false, start: 1, items: [[text('c')]] },
    ])
  })

  it('goes on counting after what interrupts a list, and keeps wrapped items whole', () => {
    const steps =
      '1. Stop it\n   ```sh\n   docker compose down\n   ```\n2. Back up\n   and wait\n3. Start'

    expect(parseMarkdown(steps)).toEqual([
      { kind: 'list', ordered: true, start: 1, items: [[text('Stop it')]] },
      { kind: 'code', text: '   docker compose down' },
      {
        kind: 'list',
        ordered: true,
        start: 2,
        items: [[text('Back up and wait')], [text('Start')]],
      },
    ])
    expect(parseMarkdown('- a\nb')).toEqual([
      { kind: 'list', ordered: false, start: 1, items: [[text('a')]] },
      { kind: 'paragraph', content: [text('b')] },
    ])
  })

  it('tells code in a line from a block of it', () => {
    expect(parseMarkdown('```docker compose pull```\n\n## Breaking')).toEqual([
      { kind: 'paragraph', content: [{ kind: 'code', text: 'docker compose pull' }] },
      { kind: 'heading', content: [text('Breaking')] },
    ])
    expect(parseMarkdown('````\n```\nx\n```\n````\ny')).toEqual([
      { kind: 'code', text: '```\nx\n```' },
      { kind: 'paragraph', content: [text('y')] },
    ])
  })

  it('takes the #s off that close a heading', () => {
    expect(heading('## New ##')).toEqual({ kind: 'heading', content: [text('New')] })
    expect(heading('# For C#')).toEqual({ kind: 'heading', content: [text('For C#')] })
  })

  it('takes no longer for notes that are made to', () => {
    const start = performance.now()

    for (const part of [' ', '#', '[', '`', '*', '* ', '<!--', '**a', '[a](', '- ']) {
      parseMarkdown(`# a${part.repeat(20_000 / part.length)}b`)
      parseMarkdown(`${part.repeat(20_000 / part.length)}b`)
    }

    expect(performance.now() - start).toBeLessThan(2000)
  })

  it('has nothing to say about nothing', () => {
    expect(parseMarkdown('')).toEqual([])
  })
})

describe('parseInline', () => {
  it('makes links of web addresses alone', () => {
    expect(parseInline('[docs](https://example.com/a), see https://example.com/b.')).toEqual([
      { kind: 'link', text: 'docs', to: 'https://example.com/a' },
      text(', see '),
      { kind: 'link', text: 'https://example.com/b', to: 'https://example.com/b' },
      text('.'),
    ])

    for (const harmless of [
      '[x](javascript:alert(1))',
      '<img src=x onerror=alert(1)>',
      '[x](//a)',
    ]) {
      expect(parseInline(harmless)).toEqual([text(harmless)])
    }
  })

  it('reads code and emphasis, and leaves arithmetic alone', () => {
    expect(parseInline('`a * b` is *so* 2 * 3 * 4')).toEqual([
      { kind: 'code', text: 'a * b' },
      text(' is '),
      { kind: 'emphasis', text: 'so' },
      text(' 2 * 3 * 4'),
    ])
  })
})
