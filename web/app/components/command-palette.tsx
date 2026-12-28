import { Search } from 'lucide-react'
import { useEffect, useId, useState, type KeyboardEvent } from 'react'
import { useLocation, useNavigate } from 'react-router'

import { attempt } from '~/api/attempt'
import { createBrowserClient, type SearchHit } from '~/api/client'
import { useModal } from '~/components/dialog'
import { NEW_ALERT } from '~/lib/alert-link'
import { useAppearance } from '~/lib/appearance-context'
import { filterCommands, fits, kindLabel, type Command } from '~/lib/commands'
import { toggledLayoutPath } from '~/lib/edit-layout'
import { isPath, webAddress } from '~/lib/links'
import { navEntries } from '~/lib/plugins'
import { usePluginList } from '~/lib/plugins-context'
import { useSignOut } from '~/lib/use-sign-out'

const SEARCH_DELAY_MS = 150
/** The longest search that the API takes. */
const MAX_QUERY = 100

interface Entry extends Command {
  run: () => void
}

/** Finds pages, things to do, and what the API knows of. */
export function CommandPalette({ onClose }: { onClose: () => void }) {
  const id = useId()
  const dialog = useModal()
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState(0)
  const { failure, signOut } = useSignOut()
  const commands = useCommands(signOut)
  const { hits, searching, failed } = useSearch(query)
  const navigate = useNavigate()

  const found = hits.flatMap((hit, index): Entry[] => {
    const address = isPath(hit.url) ? hit.url : webAddress(hit.url)

    // Something without a page of its own cannot be opened.
    return address === undefined
      ? []
      : [
          {
            id: `hit-${index}`,
            title: hit.title,
            hint: [kindLabel(hit.kind), hit.subtitle].filter(Boolean).join(' · '),
            run() {
              if (isPath(hit.url)) {
                void navigate(hit.url)
              } else {
                window.open(address, '_blank', 'noopener,noreferrer')
              }
            },
          },
        ]
  })
  const groups = [
    { title: 'Pages', entries: filterCommands(commands.pages, query) },
    { title: 'Actions', entries: filterCommands(commands.actions, query) },
    { title: 'Found', entries: found },
  ].filter(({ entries }) => entries.length > 0)
  const entries = groups.flatMap((group) => group.entries)
  const current = entries[Math.min(selected, entries.length - 1)]

  const active = current && `${id}-${current.id}`

  // In view, however long the list is.
  useEffect(() => {
    if (active) {
      document.getElementById(active)?.scrollIntoView({ block: 'nearest' })
    }
  }, [active])

  function choose(entry: Entry) {
    entry.run()

    // Signing out takes a moment, and may fail.
    if (entry.id !== 'sign-out') {
      onClose()
    }
  }

  function onKeyDown(event: KeyboardEvent) {
    // Enter and the arrows belong to the input method while it composes a character.
    if (event.nativeEvent.isComposing || entries.length === 0) {
      return
    }

    const index = Math.min(selected, entries.length - 1)
    const target = {
      ArrowDown: (index + 1) % entries.length,
      ArrowUp: (index - 1 + entries.length) % entries.length,
    }[event.key]

    if (target !== undefined) {
      event.preventDefault()
      setSelected(target)
    } else if (event.key === 'Enter' && current) {
      event.preventDefault()
      choose(current)
    }
  }

  return (
    // A click beside it closes it. Escape does the same from the keyboard.
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions, jsx-a11y/click-events-have-key-events
    <dialog
      ref={dialog}
      className="lein-dialog mx-auto mt-[12dvh] mb-auto w-[min(38rem,calc(100vw-2rem))] p-0"
      aria-label="Command palette"
      onClose={onClose}
      // The backdrop belongs to the dialog itself, everything else to what is in it.
      onClick={(event) => event.target === event.currentTarget && dialog.current?.close()}
    >
      <div className="flex items-center gap-3 border-b border-border px-4 py-3">
        <Search size={16} className="shrink-0 text-muted-foreground" aria-hidden />
        <input
          className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-muted-foreground"
          type="text"
          role="combobox"
          aria-label="Search"
          aria-expanded
          aria-controls={`${id}-list`}
          aria-activedescendant={active}
          aria-autocomplete="list"
          autoComplete="off"
          spellCheck={false}
          maxLength={MAX_QUERY}
          placeholder="Search or jump to…"
          value={query}
          onKeyDown={onKeyDown}
          onChange={(event) => {
            setQuery(event.target.value)
            setSelected(0)
          }}
        />
        {searching && <span className="lein-loading text-muted-foreground" aria-hidden />}
      </div>
      {/* A <select> can neither hold these groups nor be filled while typing elsewhere. */}
      <div
        id={`${id}-list`}
        // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role
        role="listbox"
        aria-label="Results"
        className="max-h-[min(26rem,60dvh)] overflow-y-auto p-2"
      >
        {groups.map((group) => (
          // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role
          <div key={group.title} role="group" aria-label={group.title}>
            <p className="px-3 pt-2 pb-1 text-xs text-muted-foreground" aria-hidden>
              {group.title}
            </p>
            {group.entries.map((entry) => (
              // The keys go to the input, which names the option that is selected.
              // oxlint-disable-next-line jsx-a11y/click-events-have-key-events
              <div
                key={entry.id}
                id={`${id}-${entry.id}`}
                // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role
                role="option"
                tabIndex={-1}
                aria-selected={entry === current}
                className="flex cursor-pointer items-baseline justify-between gap-4 rounded-(--radius) border-l-2 border-transparent px-3 py-2 text-sm aria-selected:border-neon aria-selected:bg-foreground/8"
                onClick={() => choose(entry)}
                onPointerMove={() => setSelected(entries.indexOf(entry))}
              >
                <span className="min-w-0 truncate">{entry.title}</span>
                <span className="max-w-1/2 shrink-0 truncate text-xs text-muted-foreground">
                  {entry.hint}
                </span>
              </div>
            ))}
          </div>
        ))}
      </div>
      <div className="border-t border-border px-4 py-2 text-xs text-muted-foreground">
        {failure || failed ? (
          <span className="text-destructive" role="alert">
            {failure ?? 'The search does not answer. Pages and actions still work.'}
          </span>
        ) : (
          <output>
            {entries.length === 0
              ? searching
                ? 'Searching'
                : 'Nothing found.'
              : '↑ ↓ to choose, Enter to open, Esc to close'}
          </output>
        )}
      </div>
    </dialog>
  )
}

function useCommands(signOut: () => Promise<void>) {
  const navigate = useNavigate()
  const location = useLocation()
  const { appearance, choose } = useAppearance()
  const plugins = usePluginList()

  const page = (path: string, title: string, hint: string, keywords?: string): Entry => ({
    id: `page-${path}`,
    title,
    hint,
    keywords,
    run: () => void navigate(path),
  })
  const pages = [
    page('/', 'Overview', 'Page', 'home dashboard widgets'),
    page('/alerts', 'Alerts', 'Page', 'incidents rules channels notifications mute quiet hours'),
    ...navEntries(plugins).map(({ path, title, summary }) => page(path, title, 'Page', summary)),
    page('/settings', 'Settings', 'Page', 'go to security password sessions devices'),
    page('/settings?tab=mail', 'Mail settings', 'Page', 'smtp codes'),
    page('/settings?tab=plugins', 'Plugins', 'Page', 'settings external install extensions'),
    page('/settings?tab=updates', 'Updates', 'Page', 'settings version release upgrade'),
    page('/settings?tab=audit', 'Audit log', 'Page', 'settings history'),
    page('/settings?tab=backup', 'Backup', 'Page', 'settings export import yaml'),
  ]
  const actions: Entry[] = [
    {
      id: 'add-alert',
      title: 'Add alert rule',
      hint: 'Alerts',
      keywords: 'new create notify notification',
      run: () => void navigate(NEW_ALERT),
    },
    {
      id: 'theme',
      title: 'Toggle light or dark',
      hint: 'Theme',
      keywords: 'mode appearance color',
      run() {
        const dark =
          appearance.theme === 'system'
            ? window.matchMedia('(prefers-color-scheme: dark)').matches
            : appearance.theme === 'dark'

        choose({ ...appearance, theme: dark ? 'light' : 'dark' })
      },
    },
    {
      id: 'palette',
      title: 'Toggle Stark or Soft',
      hint: 'Palette',
      keywords: 'appearance color',
      run: () =>
        choose({ ...appearance, palette: appearance.palette === 'stark' ? 'soft' : 'stark' }),
    },
    {
      id: 'layout',
      title: 'Toggle edit layout',
      hint: 'Overview',
      keywords: 'widgets move resize arrange',
      run: () => void navigate(toggledLayoutPath(location)),
    },
    {
      id: 'sign-out',
      title: 'Sign out',
      hint: 'Account',
      keywords: 'log out logout leave',
      run: () => void signOut(),
    },
  ]

  return { pages, actions }
}

/** Asks the API, once the typing has paused. */
function useSearch(query: string) {
  const text = query.trim()
  const [answer, setAnswer] = useState<{ text: string; hits: SearchHit[]; failed: boolean }>({
    text: '',
    hits: [],
    failed: false,
  })

  useEffect(() => {
    if (text === '') {
      return
    }

    const controller = new AbortController()
    const timer = setTimeout(async () => {
      const outcome = await attempt(
        createBrowserClient().GET('/api/v1/search', {
          params: { query: { q: text } },
          signal: controller.signal,
        }),
      )

      // An answer to what was typed before must not replace a later one.
      if (!controller.signal.aborted) {
        setAnswer({ text, hits: outcome.ok ? outcome.data.results : [], failed: !outcome.ok })
      }
    }, SEARCH_DELAY_MS)

    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [text])

  if (text === '') {
    return { hits: [], searching: false, failed: false }
  }

  const searching = answer.text !== text

  return {
    // Until the next answer comes, what still fits of the last one stays.
    hits: searching ? answer.hits.filter((hit) => fits(hit, text)) : answer.hits,
    searching,
    failed: answer.failed,
  }
}
