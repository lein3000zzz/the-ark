import type { ReactNode } from 'react'

import type { CLIProxyKey, CLIProxyModelUsage, CLIProxyUsage } from '~/lib/cliproxy'
import { formatAmount, formatPercent } from '~/lib/units'

/** Who asked for what. Older versions of the proxy say more about that than newer ones. */
export function Usage({
  usage,
  focused,
}: {
  usage: CLIProxyUsage
  /** The model that a link led to. */
  focused: string | null
}) {
  const { models, api_keys } = usage

  return (
    <>
      <Breakdown title="Usage by model" empty={models.length === 0}>
        {models.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            {usage.tokens_total === null
              ? 'This version of the proxy counts neither models nor tokens, only the requests of each account and key.'
              : 'No requests were counted yet.'}
          </p>
        ) : (
          <Models models={models} focused={focused} />
        )}
      </Breakdown>
      <Breakdown title="Usage by API key" empty={api_keys.length === 0}>
        {api_keys.length === 0 ? (
          <p className="text-sm text-muted-foreground">No requests were counted by key.</p>
        ) : (
          <Keys keys={api_keys} />
        )}
      </Breakdown>
    </>
  )
}

function Breakdown({
  title,
  empty,
  children,
}: {
  title: string
  empty: boolean
  children: ReactNode
}) {
  return (
    <section
      className="lein-box grid min-w-0 grid-cols-[minmax(0,1fr)] content-start gap-4 p-5"
      aria-label={title}
    >
      <h2 className="font-medium">{title}</h2>
      {empty ? children : <div className="overflow-x-auto">{children}</div>}
    </section>
  )
}

const Head = ({ names }: { names: string[] }) => (
  <>
    {names.map((name) => (
      <th key={name} scope="col" className="lein-table-number">
        {name}
      </th>
    ))}
  </>
)

const Amounts = ({ values }: { values: [name: string, value: string][] }) => (
  <>
    {values.map(([name, value]) => (
      <td key={name} className="lein-table-number">
        {value}
      </td>
    ))}
  </>
)

function Models({ models, focused }: { models: CLIProxyModelUsage[]; focused: string | null }) {
  return (
    <table className="lein-table">
      <thead>
        <tr>
          <th scope="col">Model</th>
          <Head names={['Requests', 'Error rate', 'Tokens', 'Input', 'Output', 'Cached']} />
        </tr>
      </thead>
      <tbody>
        {models.map((one) => (
          <tr
            key={one.model}
            className={one.model === focused ? 'outline-2 -outline-offset-2 outline-neon' : ''}
            aria-current={one.model === focused || undefined}
          >
            <th scope="row" className="min-w-40 break-all">
              {one.model}
            </th>
            <Amounts
              values={[
                ['requests', formatAmount(one.requests)],
                ['errors', formatPercent(one.error_rate_pct)],
                ['tokens', formatAmount(one.tokens_total)],
                ['input', formatAmount(one.tokens_input)],
                ['output', formatAmount(one.tokens_output)],
                ['cached', formatAmount(one.tokens_cached)],
              ]}
            />
          </tr>
        ))}
      </tbody>
    </table>
  )
}

function Keys({ keys }: { keys: CLIProxyKey[] }) {
  return (
    <table className="lein-table">
      <thead>
        <tr>
          <th scope="col">Key</th>
          <th scope="col">Used by</th>
          <Head names={['Requests', 'Error rate', 'Tokens']} />
        </tr>
      </thead>
      <tbody>
        {keys.map((one) => (
          <tr key={`${one.kind} ${one.provider} ${one.name}`}>
            <th scope="row" className="min-w-32 break-all">
              <code className="lein-code">{one.name}</code>
            </th>
            <td className="text-muted-foreground">
              {one.kind === 'client'
                ? 'A client, at the proxy'
                : `The proxy, at ${[one.provider, one.host].filter(Boolean).join(', ')}`}
            </td>
            <Amounts
              values={[
                ['requests', formatAmount(one.requests)],
                ['errors', formatPercent(one.error_rate_pct)],
                ['tokens', one.tokens_total === null ? '–' : formatAmount(one.tokens_total)],
              ]}
            />
          </tr>
        ))}
      </tbody>
    </table>
  )
}
