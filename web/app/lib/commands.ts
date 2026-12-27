import type { SearchHit } from '~/api/client'

export interface Command {
  id: string
  title: string
  hint: string
  /** Words that find it too. */
  keywords?: string
}

/** The commands that have every word of the query in them, those that start with it first. */
export function filterCommands<T extends Command>(commands: T[], query: string): T[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  const first = words[0]

  if (first === undefined) {
    return commands
  }

  const matches = commands.filter(({ title, hint, keywords = '' }) => {
    const text = `${title} ${hint} ${keywords}`.toLowerCase()

    return words.every((word) => text.includes(word))
  })
  const starts = (command: T) => command.title.toLowerCase().startsWith(first)

  return [...matches.filter(starts), ...matches.filter((command) => !starts(command))]
}

/** Whether something that was found for another query can be shown for this one. */
export function fits({ title, subtitle }: SearchHit, query: string): boolean {
  const text = `${title} ${subtitle}`.toLowerCase()

  return query
    .toLowerCase()
    .split(/\s+/)
    .every((word) => text.includes(word))
}

const KIND_LABELS: Record<string, string> = {
  bookmark: 'Bookmark',
  widget: 'Widget',
  connector: 'Connector',
}

/** What a hit is, for people. A connector has its own words for what it knows of. */
export function kindLabel(kind: SearchHit['kind']): string {
  return KIND_LABELS[kind] ?? kind.charAt(0).toUpperCase() + kind.slice(1).replaceAll('_', ' ')
}
