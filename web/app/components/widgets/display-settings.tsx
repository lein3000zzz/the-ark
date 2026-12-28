import type { ConnectorBody } from '~/api/client'
import { Choice } from '~/components/choice'
import { SelectField } from '~/components/form-select'
import { SwitchField } from '~/components/form-switch'
import {
  CONNECTOR_KINDS,
  DENSITIES,
  displayControls,
  withDensity,
  withSetting,
  type Display,
} from '~/lib/widget-config'
import type { WidgetKind } from '~/lib/widgets'

interface DisplaySettingsProps {
  kind: WidgetKind
  /** The connectors there are, of every kind, or null if they were not loaded. */
  connectors: ConnectorBody[] | null
  display: Display
  onDisplay: (display: Display) => void
  /** The ID of the only connector that is shown, or nothing for all of them. */
  pin: string
  onPin: (id: string) => void
}

/** How a widget looks and what is on it: a density first, and then each thing by itself. */
export function DisplaySettings({
  kind,
  connectors,
  display,
  onDisplay,
  pin,
  onPin,
}: DisplaySettingsProps) {
  const about = CONNECTOR_KINDS[kind]
  const controls = displayControls(kind, display)

  return (
    <fieldset className="grid min-w-0 gap-4 border-t border-border pt-4">
      <legend className="float-left text-sm font-medium">Display</legend>
      <div className="clear-both grid gap-4">
        <Choice
          label="Density"
          options={DENSITIES}
          selected={display.density}
          onSelect={(density) => onDisplay(withDensity(kind, display, density))}
        />
        {about && <PinnedConnector about={about} connectors={connectors} pin={pin} onPin={onPin} />}
        {controls.map((control) => {
          const { name, label } = control

          return control.type === 'switch' ? (
            <SwitchField
              key={name}
              label={label}
              hint={control.hint}
              checked={control.value === true}
              onChange={({ target }) => onDisplay(withSetting(kind, display, name, target.checked))}
            />
          ) : (
            <div key={name} className="grid gap-1.5">
              <span className="text-sm" aria-hidden>
                {label}
              </span>
              <Choice
                label={label}
                options={control.options.map((option) => ({
                  id: String(option.value),
                  label: option.label,
                }))}
                selected={String(control.value)}
                onSelect={(id) => {
                  const option = control.options.find(({ value }) => String(value) === id)

                  if (option) {
                    onDisplay(withSetting(kind, display, name, option.value))
                  }
                }}
              />
            </div>
          )
        })}
      </div>
    </fieldset>
  )
}

interface PinnedConnectorProps {
  /** The kind of connector that the widget is about. */
  about: string
  connectors: ConnectorBody[] | null
  pin: string
  onPin: (id: string) => void
}

/** Whether a widget is about all connectors of a kind, or about one of them. */
export function PinnedConnector({ about, connectors, pin, onPin }: PinnedConnectorProps) {
  const own = (connectors ?? []).filter(({ kind }) => kind === about)

  return (
    <SelectField
      label="Connector"
      value={pin}
      onChange={({ target }) => onPin(target.value)}
      options={[
        { value: '', label: 'All connectors' },
        ...own.map(({ id, name }) => ({ value: id, label: name })),
        // It stays to be chosen, or saving anything else would change it.
        ...(pin && !own.some(({ id }) => id === pin)
          ? [{ value: pin, label: connectors ? 'One that is gone' : 'The one chosen before' }]
          : []),
      ]}
    />
  )
}
