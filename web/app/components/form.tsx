import { useId, useSyncExternalStore, type ComponentProps, type ReactNode } from 'react'

interface FieldProps extends Omit<ComponentProps<'input'>, 'id' | 'className'> {
  label: string
  hint?: ReactNode
}

/** An input with its label, and a hint that is read out with it. */
export function Field({ label, hint, ...input }: FieldProps) {
  const id = useId()

  return (
    <div className="grid gap-1.5">
      <label htmlFor={id} className="text-sm">
        {label}
      </label>
      <input
        id={id}
        className="lein-field"
        aria-describedby={hint ? `${id}-hint` : undefined}
        {...input}
      />
      {hint && (
        <p id={`${id}-hint`} className="text-xs text-muted-foreground">
          {hint}
        </p>
      )}
    </div>
  )
}

export interface Message {
  kind: 'done' | 'failed'
  text: string
}

/** How the last thing went. */
export function MessageNotice({ message }: { message: Message | null }) {
  if (!message) {
    return null
  }

  return message.kind === 'failed' ? (
    <div className="lein-notice lein-notice-danger" role="alert">
      {message.text}
    </div>
  ) : (
    <output className="lein-notice">{message.text}</output>
  )
}

const never = () => () => {}

interface SubmitButtonProps {
  busy: boolean
  primary?: boolean
  disabled?: boolean
  children: ReactNode
}

/** Works once the script is there: the forms cannot be sent without it. */
export function SubmitButton({
  busy,
  primary = true,
  disabled = false,
  children,
}: SubmitButtonProps) {
  const ready = useSyncExternalStore(
    never,
    () => true,
    () => false,
  )

  return (
    <button
      type="submit"
      className={`lein-button ${primary ? 'lein-button-primary' : ''}`}
      aria-busy={busy}
      disabled={disabled || !ready}
    >
      {children}
    </button>
  )
}

/** The text of a form's field, or nothing. */
export function textOf(form: FormData, name: string): string {
  const value = form.get(name)

  return typeof value === 'string' ? value : ''
}
