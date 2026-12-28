import { Dialog } from '~/components/dialog'
import { modelsOf, type CLIProxyAccount, type CLIProxyModel } from '~/lib/cliproxy'
import { formatDateTime } from '~/lib/health'
import { plural } from '~/lib/units'

interface AccountDialogProps {
  account: CLIProxyAccount
  models: CLIProxyModel[]
  onClose: () => void
}

/** What an account serves and what it leaves out. */
export function AccountDialog({ account, models, onClose }: AccountDialogProps) {
  const serves = modelsOf(models, account.id)
  const cooling = new Set(
    serves
      .filter(({ cooling_down }) =>
        cooling_down.some(({ account_id }) => account_id === account.id),
      )
      .map(({ id }) => id),
  )
  // For a model that very many accounts serve, only some of them are named.
  const unnamed = (account.models_count ?? 0) - serves.length
  const facts = [
    ['Provider', account.provider],
    ['File', account.file_name],
    ['Index', account.auth_index],
    ['Plan', account.plan],
    ['Tier', [account.tier, account.tier_id].filter(Boolean).join(', ')],
    ['Last updated', account.updated_at ? formatDateTime(account.updated_at) : 'Unknown'],
  ].filter(([, value]) => value)

  return (
    <Dialog title={account.label} wide onClose={onClose}>
      <div className="grid grid-cols-[minmax(0,1fr)] gap-5 text-sm">
        <dl className="lein-facts">
          {facts.map(([name, value]) => (
            <div key={name}>
              <dt>{name}</dt>
              <dd>{value}</dd>
            </div>
          ))}
        </dl>
        <section className="grid gap-2" aria-label="Models">
          <h3 className="font-medium">
            {account.models_count === null ? 'Models' : plural(account.models_count, 'model')}
          </h3>
          {serves.length === 0 ? (
            <p className="text-muted-foreground">
              {account.models_count === 0
                ? 'It serves none.'
                : unnamed > 0
                  ? 'Too many accounts serve them to name each one. The Models tab has all of them.'
                  : 'Which ones it serves is not known.'}
            </p>
          ) : (
            <ul className="flex flex-wrap gap-1">
              {serves.map(({ id }) => (
                <li
                  key={id}
                  className={`lein-chip break-all ${
                    cooling.has(id) ? 'border-dashed border-destructive text-destructive' : ''
                  }`}
                >
                  {id}
                  {cooling.has(id) && ' (cooling down)'}
                </li>
              ))}
            </ul>
          )}
        </section>
        {serves.length > 0 && unnamed > 0 && (
          <p className="text-xs text-muted-foreground">
            {plural(unnamed, 'model')} more, as too many accounts serve them to name each one.
          </p>
        )}
        <section className="grid gap-2" aria-label="Excluded models">
          <h3 className="font-medium">Excluded</h3>
          {account.excluded_models.length === 0 ? (
            <p className="text-muted-foreground">
              Nothing is excluded for its provider. What only this account leaves out is in its
              file, which is not read.
            </p>
          ) : (
            <ul className="flex flex-wrap gap-1">
              {account.excluded_models.map((pattern) => (
                <li key={pattern} className="lein-chip break-all">
                  {pattern}
                </li>
              ))}
            </ul>
          )}
        </section>
        <div>
          <button type="button" className="lein-button" onClick={onClose}>
            Close
          </button>
        </div>
      </div>
    </Dialog>
  )
}
