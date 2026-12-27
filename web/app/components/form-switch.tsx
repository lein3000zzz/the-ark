import { useId, type ComponentProps, type ReactNode } from 'react'

interface SwitchFieldProps extends Omit<
  ComponentProps<'input'>,
  'id' | 'className' | 'type' | 'role'
> {
  label: string
  hint?: ReactNode
}

/** Something to turn on or off, with a hint that is read out with it. */
export function SwitchField({ label, hint, ...input }: SwitchFieldProps) {
  const id = useId()

  return (
    <div className="grid gap-1">
      <label htmlFor={id} className="flex items-center gap-2 text-sm">
        <input
          id={id}
          type="checkbox"
          // A checkbox says by itself whether it is on, and must not say it twice.
          // oxlint-disable-next-line jsx-a11y/role-has-required-aria-props
          role="switch"
          className="lein-switch"
          aria-describedby={hint ? `${id}-hint` : undefined}
          {...input}
        />
        {label}
      </label>
      {hint && (
        <p id={`${id}-hint`} className="text-xs text-muted-foreground">
          {hint}
        </p>
      )}
    </div>
  )
}
