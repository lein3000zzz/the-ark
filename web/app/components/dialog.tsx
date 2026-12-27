import { useEffect, useId, useRef, type ReactNode } from 'react'
import { createPortal } from 'react-dom'

/** Opens a <dialog> as long as it is rendered, and gives the focus back after that. */
export function useModal() {
  const dialog = useRef<HTMLDialogElement>(null)

  useEffect(() => {
    const opener = document.activeElement
    const element = dialog.current

    if (element && !element.open) {
      element.showModal()
    }

    return () => {
      // The browser does this for a dialog that is closed, but not for one that is taken away.
      if (opener instanceof HTMLElement && opener.isConnected) {
        opener.focus({ preventScroll: true })
      }
    }
  }, [])

  return dialog
}

interface DialogProps {
  title: string
  wide?: boolean
  onClose: () => void
  children: ReactNode
}

/** A dialog that is open for as long as it is rendered. Escape closes it. */
export function Dialog({ title, wide = false, onClose, children }: DialogProps) {
  const id = useId()
  const dialog = useModal()

  // Not where it was opened: when a widget is moved, what is in it stops being on top.
  return createPortal(
    <dialog
      ref={dialog}
      className={`lein-dialog m-auto max-h-[calc(100dvh-2rem)] overflow-y-auto ${
        wide ? 'w-[min(48rem,calc(100vw-2rem))]' : ''
      }`}
      aria-labelledby={id}
      onClose={onClose}
    >
      <h2 id={id} className="mb-4 font-medium">
        {title}
      </h2>
      {children}
    </dialog>,
    document.body,
  )
}

interface DeleteButtonProps {
  /** What goes away, such as "bookmark". */
  what: string
  busy: boolean
  /** Whether the first of the two clicks was made. */
  asked: boolean
  onAsk: () => void
  onDelete: () => void
}

/** Asks once more in its own place, rather than in a dialog over the dialog. */
export function DeleteButton({ what, busy, asked, onAsk, onDelete }: DeleteButtonProps) {
  return (
    <button
      type="button"
      className="lein-button lein-button-danger"
      aria-busy={asked && busy}
      onClick={asked ? onDelete : onAsk}
    >
      {asked ? `Really delete this ${what}` : 'Delete'}
    </button>
  )
}
