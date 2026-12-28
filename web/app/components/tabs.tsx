import { useRef, type KeyboardEvent, type ReactNode } from 'react'

interface TabsProps<T extends string> {
  label: string
  tabs: { id: T; title: string }[]
  selected: T
  onSelect: (id: T) => void
  /** What the IDs of the elements begin with, for tabs that are not the only ones of a page. */
  prefix?: string
  /** The panel of the selected tab. */
  children: ReactNode
}

/** Tabs that work with the arrow keys, Home and End. */
export function Tabs<T extends string>({
  label,
  tabs,
  selected,
  onSelect,
  prefix = 'tab',
  children,
}: TabsProps<T>) {
  const list = useRef<HTMLDivElement>(null)

  function onKeyDown(event: KeyboardEvent) {
    const current = tabs.findIndex(({ id }) => id === selected)
    const target = {
      ArrowRight: (current + 1) % tabs.length,
      ArrowLeft: (current - 1 + tabs.length) % tabs.length,
      Home: 0,
      End: tabs.length - 1,
    }[event.key]
    const tab = target === undefined ? undefined : tabs[target]

    if (tab) {
      event.preventDefault()
      onSelect(tab.id)
      list.current?.querySelectorAll<HTMLElement>('[role="tab"]')[tabs.indexOf(tab)]?.focus()
    }
  }

  return (
    <div className="grid grid-cols-1 gap-6">
      <div ref={list} className="lein-tabs" role="tablist" aria-label={label}>
        {tabs.map(({ id, title }) => (
          <button
            key={id}
            id={`${prefix}-${id}`}
            type="button"
            role="tab"
            aria-selected={id === selected}
            aria-controls={`${prefix}-panel`}
            tabIndex={id === selected ? 0 : -1}
            onClick={() => onSelect(id)}
            onKeyDown={onKeyDown}
          >
            {title}
          </button>
        ))}
      </div>
      <div id={`${prefix}-panel`} role="tabpanel" aria-labelledby={`${prefix}-${selected}`}>
        {children}
      </div>
    </div>
  )
}
