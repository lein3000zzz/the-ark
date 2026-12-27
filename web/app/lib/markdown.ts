/** A part of a line. */
export type Inline =
  | { kind: 'text' | 'code' | 'strong' | 'emphasis'; text: string }
  | { kind: 'link'; text: string; to: string }

export type Block =
  | { kind: 'heading'; content: Inline[] }
  | { kind: 'paragraph'; content: Inline[] }
  | { kind: 'code'; text: string }
  | { kind: 'list'; ordered: boolean; start: number; items: Inline[][] }

const HEADING = /^ {0,3}#{1,6}\s+(.*)$/
const BULLET = /^\s*[-*+]\s+(.*)$/
const NUMBER = /^\s*(\d{1,9})[.)]\s+(.*)$/
// Code between backticks on one line is no block, however many there are.
const FENCE = /^\s*(`{3,}(?=[^`]*$)|~{3,})/
const RULE = /^\s*([-*_])(\s*\1){2,}\s*$/
const INDENTED = /^\s{2,}\S/

/** Without the #s that may close a heading. Step by step, as a long line of spaces takes a regular expression ages. */
function headingText(raw: string): string {
  let end = raw.trimEnd().length

  while (raw[end - 1] === '#') {
    end -= 1
  }

  // Such as C#, where it belongs to the word.
  return raw[end - 1] === ' ' || end === 0 ? raw.slice(0, end).trim() : raw.trim()
}

/**
 * Reads the Markdown that release notes are written in: headings, lists, code, links and
 * emphasis. Anything else stays as it was typed, HTML included, so nothing in it can become
 * more than text and links.
 */
export function parseMarkdown(source: string): Block[] {
  const blocks: Block[] = []
  // GitHub's own notes have comments in them that are not for reading.
  const lines = source.replaceAll(/<!--[\s\S]*?-->/g, '').split(/\r?\n/)
  let paragraph: string[] = []
  // The item that lines are being added to, as they were typed.
  let item: string[] | null = null

  function end() {
    const list = blocks.at(-1)

    if (item && list?.kind === 'list') {
      list.items.push(parseInline(item.join(' ')))
    }

    if (paragraph.length > 0) {
      blocks.push({ kind: 'paragraph', content: parseInline(paragraph.join(' ')) })
    }

    item = null
    paragraph = []
  }

  for (let index = 0; index < lines.length; index += 1) {
    const line = lines[index] ?? ''
    const fence = FENCE.exec(line)?.[1]
    const heading = HEADING.exec(line)?.[1]
    const bullet = RULE.test(line) ? undefined : BULLET.exec(line)?.[1]
    const [, number, numbered] = NUMBER.exec(line) ?? []
    const text = bullet ?? numbered

    if (fence) {
      const last = endOfFence(lines, index, fence)

      end()
      blocks.push({ kind: 'code', text: lines.slice(index + 1, last).join('\n') })
      index = last
    } else if (heading !== undefined) {
      end()
      blocks.push({ kind: 'heading', content: parseInline(headingText(heading)) })
    } else if (text !== undefined) {
      const ordered = bullet === undefined

      end()

      const before = blocks.at(-1)

      if (before?.kind !== 'list' || before.ordered !== ordered) {
        blocks.push({ kind: 'list', ordered, start: ordered ? Number(number) : 1, items: [] })
      }

      item = [text]
    } else if (line.trim() === '' || RULE.test(line)) {
      end()
    } else if (item && INDENTED.test(line)) {
      ;(item as string[]).push(line.trim())
    } else {
      if (item) {
        end()
      }

      paragraph.push(line.trim())
    }
  }

  end()

  return blocks
}

/** The line that closes a block of code: at least as many of the same character, and nothing else. */
function endOfFence(lines: string[], start: number, fence: string): number {
  const last = lines.findIndex((line, index) => {
    const text = line.trim()

    return index > start && text.startsWith(fence) && text.replaceAll(fence.charAt(0), '') === ''
  })

  return last === -1 ? lines.length : last
}

const INLINE = new RegExp(
  [
    /`+([^`]+)`+/, // 1: code
    /\[([^\][]{1,300})\]\((https?:\/\/[^\s)]+)\)/, // 2, 3: a link
    /\*\*([^*]+)\*\*/, // 4: strong
    /(?<![\w*])\*([^*\s][^*]*)\*(?![\w*])/, // 5: emphasis
    /(https?:\/\/[^\s<>"'`)\]]+)/, // 6: an address by itself
  ]
    .map(({ source }) => source)
    .join('|'),
  'g',
)

export function parseInline(source: string): Inline[] {
  const parts: Inline[] = []
  let end = 0

  function addText(text: string) {
    if (text) {
      parts.push({ kind: 'text', text })
    }
  }

  for (const match of source.matchAll(INLINE)) {
    const [whole, code, label, target, strong, emphasis, address] = match

    addText(source.slice(end, match.index))
    end = match.index + whole.length

    if (code) {
      parts.push({ kind: 'code', text: code.trim() })
    } else if (label && target) {
      parts.push({ kind: 'link', text: label, to: target })
    } else if (strong) {
      parts.push({ kind: 'strong', text: strong })
    } else if (emphasis) {
      parts.push({ kind: 'emphasis', text: emphasis })
    } else if (address) {
      // The full stop belongs to the sentence.
      const to = address.replace(/[.,;:!?]+$/, '')

      parts.push({ kind: 'link', text: shorten(to), to })
      addText(address.slice(to.length))
    }
  }

  addText(source.slice(end))

  return parts
}

/** Pull requests as GitHub shows them, such as #12. */
function shorten(address: string): string {
  const pull = /^https:\/\/github\.com\/[^/]+\/[^/]+\/pull\/(\d+)$/.exec(address)?.[1]

  return pull ? `#${pull}` : address
}
