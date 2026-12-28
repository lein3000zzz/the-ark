import { RefreshCw } from 'lucide-react'
import { useState } from 'react'

import { Choice } from '~/components/choice'
import {
  filterModels,
  isInState,
  type CLIProxyAccount,
  type CLIProxyModel,
  type ModelState,
} from '~/lib/cliproxy'
import { refreshModels, type ProxyActions } from '~/lib/cliproxy-actions'
import { formatUntil, plural } from '~/lib/units'

import { ActionButton } from './action-button'

const STATES: { id: ModelState; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'available', label: 'Available' },
  { id: 'cooling', label: 'Cooling down' },
  { id: 'excluded', label: 'Excluded' },
]

/** How many rows are drawn at first. */
const FIRST_ROWS = 100

interface ModelsProps {
  models: CLIProxyModel[]
  /** How many are served, or null if this version of the proxy does not say. */
  total: number | null
  accounts: CLIProxyAccount[]
  actions: ProxyActions
  /** The time in milliseconds. */
  now: number
  /** What a link searches for, or nothing. */
  linked: string
  /** Forgets that link, once someone searches for something else. */
  onFilter: () => void
}

/** Every model that the accounts serve, or leave out. */
export function Models({ models, total, accounts, actions, now, linked, onFilter }: ModelsProps) {
  const [query, setQuery] = useState(linked)
  const [followed, setFollowed] = useState(linked)
  const [provider, setProvider] = useState('')
  const [state, setState] = useState<ModelState>('all')
  const [all, setAll] = useState(false)

  // The search of the dashboard can lead to another model while this is open.
  if (linked !== followed) {
    setFollowed(linked)

    if (linked) {
      setQuery(linked)
      setProvider('')
      setState('all')
    }
  }

  const providers = [...new Set(models.flatMap((model) => model.providers))].toSorted()
  const fitting = filterModels(models, { query, provider, state })
  const shown = all ? fitting : fitting.slice(0, FIRST_ROWS)
  const labels = new Map(accounts.map(({ id, label }) => [id, label]))

  return (
    <section
      className="lein-box grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 p-5"
      aria-labelledby="models-title"
    >
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h2 id="models-title" className="font-medium">
          Models
        </h2>
        <ActionButton actions={actions} intent={refreshModels()} icon={RefreshCw} />
      </header>
      {total === null && (
        <p className="text-sm text-muted-foreground">
          Which models the accounts serve is not known. An older version of the proxy does not say.
        </p>
      )}
      <div className="flex flex-wrap items-center gap-3">
        <input
          type="search"
          className="lein-field w-full sm:w-56"
          aria-label="Search models"
          placeholder="Model, owner or provider"
          value={query}
          onChange={({ target }) => {
            setQuery(target.value)
            onFilter()
          }}
        />
        <Choice
          label="State"
          options={STATES}
          selected={state}
          onSelect={(id) => {
            setState(id)
            onFilter()
          }}
        />
        {(providers.length > 1 || provider) && (
          <select
            className="lein-field w-auto"
            aria-label="Provider"
            value={provider}
            onChange={({ target }) => {
              setProvider(target.value)
              onFilter()
            }}
          >
            <option value="">All providers</option>
            {(provider && !providers.includes(provider) ? [...providers, provider] : providers).map(
              (name) => (
                <option key={name} value={name}>
                  {name}
                </option>
              ),
            )}
          </select>
        )}
        <output className="ml-auto text-xs text-muted-foreground">
          {fitting.length} of {models.length}
        </output>
      </div>
      {fitting.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {models.length === 0 ? 'No model is known.' : 'No model fits.'}
        </p>
      ) : (
        <div className="overflow-x-auto">
          <table className="lein-table">
            <thead>
              <tr>
                <th scope="col">Model</th>
                <th scope="col">Provider</th>
                <th scope="col">Status</th>
                <th scope="col">Accounts</th>
                <th scope="col">Cooldowns</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((model) => (
                <tr key={model.id}>
                  <Cells model={model} labels={labels} now={now} />
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {shown.length < fitting.length && (
        <button
          type="button"
          className="lein-button lein-button-small justify-self-start"
          onClick={() => setAll(true)}
        >
          Show {fitting.length - shown.length} more
        </button>
      )}
    </section>
  )
}

/** The names of accounts by their IDs. */
type Labels = Map<string, string>

function Cells({ model, labels, now }: { model: CLIProxyModel; labels: Labels; now: number }) {
  const { id, display_name, owned_by, providers, accounts, accounts_total, cooling_down } = model

  return (
    <>
      <th scope="row" className="min-w-48 align-top break-all">
        <code className="lein-code">{id}</code>
        {display_name && display_name !== id && (
          <span className="block text-xs text-muted-foreground">{display_name}</span>
        )}
      </th>
      <td className="align-top">
        <span className="flex flex-wrap gap-1">
          {providers.map((name) => (
            <span key={name} className="lein-chip">
              {name}
            </span>
          ))}
        </span>
        {owned_by && !providers.includes(owned_by) && (
          <span className="block text-xs text-muted-foreground">by {owned_by}</span>
        )}
      </td>
      <td className="align-top whitespace-nowrap">
        <State model={model} />
      </td>
      <td className="min-w-40 align-top">
        {accounts_total === 0 ? (
          'None'
        ) : (
          <details className="lein-fold">
            <summary>
              {model.available_count} of {plural(accounts_total, 'account')}
            </summary>
            <Names ids={accounts} total={accounts_total} labels={labels} />
          </details>
        )}
        {model.excluded_by.length > 0 && (
          <details className="lein-fold text-muted-foreground">
            <summary>Excluded by {model.excluded_by.length}</summary>
            <Names ids={model.excluded_by} total={model.excluded_by.length} labels={labels} />
          </details>
        )}
      </td>
      <td className="min-w-48 align-top">
        {cooling_down.length === 0 ? (
          '–'
        ) : (
          <ul className="grid gap-1 text-xs text-muted-foreground">
            {cooling_down.map(({ account_id, reason, retry_at }) => (
              <li key={account_id} className="break-words">
                {[`${labels.get(account_id) ?? account_id}: ${reason}`, formatUntil(retry_at, now)]
                  .filter(Boolean)
                  .join(', again ')}
              </li>
            ))}
          </ul>
        )}
      </td>
    </>
  )
}

function State({ model }: { model: CLIProxyModel }) {
  if (isInState(model, 'available')) {
    return <span className="lein-chip lein-chip-strong lein-chip-live">Available</span>
  }

  if (isInState(model, 'cooling')) {
    return (
      <span className="lein-chip border-dashed border-destructive text-destructive">
        Cooling down
      </span>
    )
  }

  return model.accounts_total === 0 ? (
    <span className="lein-chip">Excluded</span>
  ) : (
    <span className="lein-chip border-destructive text-destructive">Not available</span>
  )
}

function Names({ ids, total, labels }: { ids: string[]; total: number; labels: Labels }) {
  return (
    <span className="flex flex-wrap gap-1 pt-2">
      {ids.map((id) => (
        <span key={id} className="lein-chip break-all">
          {labels.get(id) ?? id}
        </span>
      ))}
      {total > ids.length && (
        <span className="text-xs text-muted-foreground">and {total - ids.length} more</span>
      )}
    </span>
  )
}
