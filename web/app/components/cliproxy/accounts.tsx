import { useEffect, useRef, useState } from 'react'

import { filterAccounts, type CLIProxyAccount } from '~/lib/cliproxy'
import { formatDateTime } from '~/lib/health'
import { formatAmount, formatPercent, formatUntil, share } from '~/lib/units'

interface AccountsProps {
  accounts: CLIProxyAccount[]
  /** How many there are, of which some may have been left out. */
  total: number | null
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

export function Accounts({ accounts, total, now, focused }: AccountsProps) {
  const [query, setQuery] = useState('')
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
      <h2 id="accounts-title" className="font-medium">
        Accounts
      </h2>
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
                <th scope="col" className="lein-table-number">
                  Requests
                </th>
                <th scope="col" className="lein-table-number">
                  Failed
                </th>
                <th scope="col">Last updated</th>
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
                  <Cells account={account} now={now} />
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

function Cells({ account, now }: { account: CLIProxyAccount; now: number }) {
  const { provider, label, plan, status, message, retry_at, model_cooldowns, updated_at } = account
  const { label: state, look } = STATES[status]
  const until = formatUntil(retry_at, now)

  return (
    <>
      <td>
        <span className="lein-chip">{provider}</span>
      </td>
      <th scope="row" className="min-w-48 break-all">
        {label}
        {plan && <span className="block text-xs text-muted-foreground">{plan}</span>}
      </th>
      <td className="whitespace-nowrap">
        <span className={`lein-chip ${look}`}>{state}</span>
      </td>
      <td className="min-w-48">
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
      <td className="lein-table-number">{formatAmount(account.requests)}</td>
      <td className="lein-table-number">
        {formatAmount(account.failed)}
        {account.failed > 0 && (
          <span className="block text-xs text-muted-foreground">
            {formatPercent(share(account.failed, account.requests))}
          </span>
        )}
      </td>
      <td className="whitespace-nowrap text-muted-foreground">
        {updated_at ? formatDateTime(updated_at) : 'Unknown'}
      </td>
    </>
  )
}
