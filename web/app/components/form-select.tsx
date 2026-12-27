import { useId, type ComponentProps } from 'react'

interface SelectFieldProps extends Omit<ComponentProps<'select'>, 'id' | 'className'> {
  label: string
  options: { value: string; label: string }[]
}

export function SelectField({ label, options, ...select }: SelectFieldProps) {
  const id = useId()

  return (
    <div className="grid gap-1.5">
      <label htmlFor={id} className="text-sm">
        {label}
      </label>
      <select id={id} className="lein-field" {...select}>
        {options.map(({ value, label: text }) => (
          <option key={value} value={value}>
            {text}
          </option>
        ))}
      </select>
    </div>
  )
}
