import { Search } from 'lucide-react'
import { useEffect, useState } from 'react'

import { CommandPalette } from './command-palette'

/** Opens the command palette, by a click or with its shortcut from anywhere. */
export function CommandTrigger() {
  const [open, setOpen] = useState(false)

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      const shortcut =
        (event.metaKey || event.ctrlKey) &&
        !event.shiftKey &&
        !event.altKey &&
        event.key.toLowerCase() === 'k'

      if (shortcut) {
        event.preventDefault()

        // Not over another dialog, whose input it would hide.
        setOpen((current) => !current && !document.querySelector('dialog[open]'))
      }
    }

    window.addEventListener('keydown', onKeyDown)

    return () => window.removeEventListener('keydown', onKeyDown)
  }, [])

  return (
    <>
      <button
        type="button"
        className="lein-button lein-button-small"
        aria-label="Open the command palette"
        aria-haspopup="dialog"
        aria-keyshortcuts="Meta+K Control+K"
        onClick={() => setOpen(true)}
      >
        <Search size={13} aria-hidden />
        <kbd className="font-sans">⌘K</kbd>
      </button>
      {open && <CommandPalette onClose={() => setOpen(false)} />}
    </>
  )
}
