interface ChoiceProps<T extends string> {
  /** What is chosen, for those who cannot see it. */
  label: string
  options: readonly { id: T; label: string }[]
  selected: T
  onSelect: (id: T) => void
}

/** One of a few, side by side. Scrolls by itself where there is too little room. */
export function Choice<T extends string>({ label, options, selected, onSelect }: ChoiceProps<T>) {
  return (
    <div className="max-w-full overflow-x-auto p-0.5">
      <fieldset className="lein-choice" aria-label={label}>
        {options.map(({ id, label: text }) => (
          <button
            key={id}
            type="button"
            className="whitespace-nowrap"
            aria-pressed={id === selected}
            onClick={() => onSelect(id)}
          >
            {text}
          </button>
        ))}
      </fieldset>
    </div>
  )
}
