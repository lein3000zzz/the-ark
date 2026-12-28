import { KeyRound } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'

import {
  filterAccounts,
  namesAccount,
  sharingFile,
  type CLIProxyAccount,
  type CLIProxyModel,
} from '~/lib/cliproxy'
import {
  refreshCredentials,
  resetCooldown,
  setStatus,
  verify,
  type ProxyActions,
} from '~/lib/cliproxy-actions'
import { formatAmount, formatPercent, formatUntil, share } from '~/lib/units'

import { AccountDialog } from './account-dialog'
import { ActionButton, ReadOnlyChip } from './action-button'
import { RecentRequests } from './recent-requests'

interface AccountsProps {
  accounts: CLIProxyAccount[]
  /** How many there are, of which some may have been left out. */
  total: number | null
  models: CLIProxyModel[]
  actions: ProxyActions
  /** The time in milliseconds. */
  now: number
  /** The ID of the account that a link led to. It is shown whatever is searched for. */
  focused: string | null
}

const STATES: Record<CLIProxyAccount['status'], { label: string; look: string }> = {
  active: { label: 'Active', look: 'lein-chip-strong lein-chip-live' },
  cooldown: { label: 'Cooling down', look: 'border-dashed border-destructive text-destructive' },
  error: { label: 'Error', look: 'border-destructive text-destructive' },
  disabled: { label: 'Disabled', look: '' },
}

export function Accounts({ accounts, total, models, actions, now, focused }: AccountsProps) {
  const [query, setQuery] = useState('')
  const [opened, setOpened] = useState<string | null>(null)
  const open = accounts.find(({ id }) => id === opened)

  // Once it is gone, its details do not come back by themselves.
  if (opened !== null && !open) {
    setOpened(null)
  }

  const row = useRef<HTMLTableRowElement>(null)
  const fitting = new Set(filterAccounts(accounts, query))
  const shown = accounts.filter((account) => fitting.has(account) || account.id === focused)

  // Once for each link, and not with every new measurement.
  useEffect(() => {
    if (focused) {
      row.current?.scrollIntoView({ block: 'center' })
    }
  }, [focused])

  return (
    <section
      className="lein-box grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 p-5"
      aria-labelledby="accounts-title"
    >
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h2 id="accounts-title" className="font-medium">
          Accounts
        </h2>
        <ReadOnlyChip reason={actions.readOnly} />
        {!actions.readOnly && accounts.length > 0 && (
          <ActionButton actions={actions} intent={refreshCredentials()} icon={KeyRound} />
        )}
      </header>
      <div className="flex flex-wrap items-center gap-3">
        <input
          type="search"
          className="lein-field w-full sm:w-56"
          aria-label="Search accounts"
          placeholder="Provider, account or state"
          value={query}
          onChange={({ target }) => setQuery(target.value)}
        />
        <output className="ml-auto text-xs text-muted-foreground">
          {shown.length} of {total ?? accounts.length}
        </output>
      </div>
      {shown.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {total === null
            ? 'The accounts could not be read.'
            : accounts.length === 0
              ? 'The proxy has no accounts that someone signed in to.'
              : 'No account fits.'}
        </p>
      ) : (
        <div className="overflow-x-auto">
          <table className="lein-table">
            <thead>
              <tr>
                <th scope="col">Provider</th>
                <th scope="col">Account</th>
                <th scope="col">Status</th>
                <th scope="col">What is wrong</th>
                <th scope="col" title="Priority and weight, where they were set">
                  Order
                </th>
                <th scope="col">Last hour</th>
                <th scope="col" className="lein-table-number">
                  Requests
                </th>
                <th scope="col">Models</th>
                {!actions.readOnly && <th scope="col">Actions</th>}
              </tr>
            </thead>
            <tbody>
              {shown.map((account) => (
                <tr
                  key={account.id}
                  ref={account.id === focused ? row : undefined}
                  className={
                    account.id === focused ? 'outline-2 -outline-offset-2 outline-neon' : ''
                  }
                  aria-current={account.id === focused || undefined}
                >
                  <Cells account={account} now={now} onOpen={() => setOpened(account.id)} />
                  {!actions.readOnly && (
                    <td>
                      <Buttons
                        account={account}
                        others={sharingFile(accounts, account)}
                        actions={actions}
                      />
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {open && <AccountDialog account={open} models={models} onClose={() => setOpened(null)} />}
    </section>
  )
}

function Buttons({
  account,
  others,
  actions,
}: {
  account: CLIProxyAccount
  /** Those that are turned on and off along with it. */
  others: CLIProxyAccount[]
  actions: ProxyActions
}) {
  const { status, auth_index, model_cooldowns } = account

  if (!namesAccount(account)) {
    return '–'
  }

  return (
    <span className="flex gap-1.5">
      {status !== 'disabled' && <ActionButton actions={actions} intent={verify(account)} />}
      {auth_index && (status === 'cooldown' || model_cooldowns.length > 0) && (
        <ActionButton actions={actions} intent={resetCooldown(account)} />
      )}
      <ActionButton actions={actions} intent={setStatus(account, status !== 'disabled', others)} />
    </span>
  )
}

function Cells({
  account,
  now,
  onOpen,
}: {
  account: CLIProxyAccount
  now: number
  onOpen: () => void
}) {
  const { provider, label, plan, tier, status, message, retry_at, model_cooldowns } = account
  const { label: state, look } = STATES[status]
  const until = formatUntil(retry_at, now)

  return (
    <>
      <td>
        <span className="lein-chip">{provider}</span>
      </td>
      <th scope="row" className="min-w-36 break-all">
        {label}
        {(plan || tier) && (
          <span className="block text-xs text-muted-foreground">
            {[...new Set([plan, tier])].filter(Boolean).join(' · ')}
          </span>
        )}
      </th>
      <td className="whitespace-nowrap">
        <span className={`lein-chip ${look}`}>{state}</span>
      </td>
      <td className="min-w-40">
        <span className="grid gap-1 break-words">
          {message}
          {until && <span className="text-xs text-muted-foreground">Tried again {until}</span>}
          {model_cooldowns.map(({ model, reason, retry_at: again }) => (
            <span key={model} className="text-xs text-muted-foreground">
              {[`${model}: ${reason}`, formatUntil(again, now)].filter(Boolean).join(', again ')}
            </span>
          ))}
          {!message && !until && model_cooldowns.length === 0 && '–'}
        </span>
      </td>
      <td className="whitespace-nowrap">
        <Order account={account} />
      </td>
      <td>
        <RecentRequests buckets={account.recent_requests} />
      </td>
      <td className="lein-table-number">
        {formatAmount(account.requests)}
        {account.failed > 0 && (
          <span className="block text-xs whitespace-nowrap text-muted-foreground">
            {formatPercent(share(account.failed, account.requests))} failed
          </span>
        )}
      </td>
      <td>
        <button
          type="button"
          className="lein-button lein-button-small"
          aria-label={`Models of ${label}`}
          onClick={onOpen}
        >
          {account.models_count ?? 'Details'}
        </button>
      </td>
    </>
  )
}

/** What the proxy goes by when it chooses between accounts. */
function Order({ account: { priority, weight } }: { account: CLIProxyAccount }) {
  if (priority === null && weight === null) {
    return '–'
  }

  return (
    <span className="grid text-xs text-muted-foreground">
      {priority !== null && <span>Priority {priority}</span>}
      {weight !== null && <span>Weight {weight}</span>}
    </span>
  )
}
