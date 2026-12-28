import type { ConnectorBody, StarterRuleBody } from '~/api/client'
import { waitingFor } from '~/lib/alert-words'
import { usePlugins } from '~/lib/plugins-context'

import { Failure, SeverityChip, Toggle } from './parts'
import { useAct } from './use-act'

interface StarterPackProps {
  pack: StarterRuleBody[]
  connectors: ConnectorBody[] | null
  onChanged: () => void
}

/** The rules that most people want, each of them one switch away. */
export function StarterPack({ pack, connectors, onChanged }: StarterPackProps) {
  const plugins = usePlugins()

  return (
    <section className="lein-box p-5" aria-labelledby="pack-title">
      <h2 id="pack-title" className="font-medium">
        Starter pack
      </h2>
      <p className="mt-1 text-sm text-muted-foreground">
        What most people want to be told of. Once on, each is a rule like any other, to be edited
        below.
      </p>
      <ul className="mt-3 divide-y divide-border">
        {pack.map((rule) => (
          <Starter
            key={rule.key}
            rule={rule}
            waiting={waitingFor(rule, connectors, plugins)}
            onChanged={onChanged}
          />
        ))}
      </ul>
    </section>
  )
}

interface StarterProps {
  rule: StarterRuleBody
  waiting: string | null
  onChanged: () => void
}

function Starter({ rule, waiting, onChanged }: StarterProps) {
  const { busy, failure, act } = useAct(onChanged)
  const { key, name, description, severity, enabled } = rule

  return (
    <li className="flex items-start gap-3 py-2.5">
      <span className="pt-0.5">
        <Toggle
          label={name}
          checked={enabled}
          busy={busy}
          onToggle={() =>
            void act((client) =>
              client.POST('/api/v1/alerts/starter-pack', { body: { key, enabled: !enabled } }),
            )
          }
        />
      </span>
      <div className="grid min-w-0 flex-1 gap-0.5">
        <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
          <span>{name}</span>
          <SeverityChip severity={severity} quiet />
          {waiting && <span className="lein-chip border-dashed">{waiting}</span>}
        </p>
        <p className="text-xs text-muted-foreground">{description}</p>
        <Failure text={failure} />
      </div>
    </li>
  )
}
