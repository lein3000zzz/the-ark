import { useId, useMemo, useState, type ReactNode } from 'react'
import { Link } from 'react-router'

import type { UIAction, UIBlock } from '~/api/client'
import { TimeSeriesChart } from '~/components/charts/time-series-chart'
import { ExternalLink } from '~/components/external-link'
import { Markdown } from '~/components/markdown'
import { Meter } from '~/components/meter'
import { StatCards } from '~/components/stat-cards'
import { Tabs } from '~/components/tabs'
import { Counts } from '~/components/widgets/connector-overview'
import { isPath } from '~/lib/links'
import { formatIn } from '~/lib/units'

const CHART_HEIGHT = 180
const COMPACT_CHART_HEIGHT = 120

type Tone = NonNullable<NonNullable<UIBlock['notice']>['tone']>
type Part<Name extends keyof UIBlock> = NonNullable<UIBlock[Name]>

interface BlockRendererProps {
  blocks: UIBlock[]
  /** For a widget or an embed, which has less room than a page. */
  compact?: boolean
  /** Does what a button is for. Without it there are no buttons. */
  onAction?: (action: UIAction) => void
  busy?: boolean
}

/**
 * Draws what a plugin describes. The blocks are data: every text of them goes through React as
 * text, every address is looked at before it becomes a link, and what is unknown is left out.
 */
export function BlockRenderer({ blocks, ...options }: BlockRendererProps) {
  return (
    <div className={`grid grid-cols-[minmax(0,1fr)] ${options.compact ? 'gap-4' : 'gap-6'}`}>
      {blocks.map((block, index) => {
        const content = contentOf(block, options)

        return (
          content && (
            // The blocks have no names, and come in their order.
            // oxlint-disable-next-line react/no-array-index-key
            <section key={`${block.type} ${index}`} className="grid min-w-0 gap-3">
              {block.title &&
                (options.compact ? (
                  <h3 className="text-xs text-muted-foreground">{block.title}</h3>
                ) : (
                  <h3 className="font-medium">{block.title}</h3>
                ))}
              {content}
            </section>
          )
        )
      })}
    </div>
  )
}

/** What is in a block, or null if this version cannot draw it or there is nothing in it. */
function contentOf(
  block: UIBlock,
  { compact = false, onAction, busy = false }: Omit<BlockRendererProps, 'blocks'>,
): ReactNode {
  switch (block.type) {
    case 'stat_cards':
      return some(block.stats) && <Stats block={block} stats={block.stats} compact={compact} />
    case 'meters':
      return some(block.meters) && <Meters meters={block.meters} />
    case 'table':
      return block.table && <Table table={block.table} label={block.title} />
    case 'chart':
      return block.chart && <Chart chart={block.chart} compact={compact} />
    case 'notice':
      return block.notice && <Notice notice={block.notice} />
    case 'facts':
      return some(block.facts) && <Facts facts={block.facts} />
    case 'actions':
      return (
        onAction &&
        some(block.actions) && <Actions actions={block.actions} busy={busy} onAction={onAction} />
      )
    case 'tabs':
      return (
        some(block.tabs) && (
          <TabGroup
            label={block.title ?? 'Parts'}
            tabs={block.tabs}
            options={{ compact, onAction, busy }}
          />
        )
      )
    case 'markdown':
      return block.markdown && <Markdown source={block.markdown} />
    default:
      // From a plugin that is newer than this app.
      return null
  }
}

const some = <T,>(list: T[] | undefined): list is T[] => list !== undefined && list.length > 0

const isTrouble = (tone: Tone | undefined): boolean => tone === 'degraded' || tone === 'error'

/** A text of a plugin, as a link if it leads to a page of the dashboard or to the web. */
function Text({ url, children }: { url?: string; children: string }) {
  if (!url) {
    return children
  }

  return isPath(url) ? (
    <Link
      to={url}
      className="underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-neon"
    >
      {children}
    </Link>
  ) : (
    <ExternalLink to={url}>{children}</ExternalLink>
  )
}

function Stats({
  block,
  stats,
  compact,
}: {
  block: UIBlock
  stats: Part<'stats'>
  compact: boolean
}) {
  return compact ? (
    <Counts
      counts={stats.map(({ label, value, tone }) => ({
        label,
        value: <span className={isTrouble(tone) ? 'text-destructive' : ''}>{value}</span>,
      }))}
    />
  ) : (
    <StatCards
      label={block.title ?? 'Numbers'}
      stats={stats.map(({ label, value, hint, tone }) => ({
        label,
        value,
        detail: hint,
        alarm: isTrouble(tone),
      }))}
    />
  )
}

function Meters({ meters }: { meters: Part<'meters'> }) {
  return (
    <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,9rem),1fr))] gap-4">
      {meters.map(({ label, pct, text, tone }, index) =>
        pct === null ? (
          // oxlint-disable-next-line react/no-array-index-key
          <p key={`${label} ${index}`} className="flex justify-between gap-3 text-sm">
            <span className="text-muted-foreground">{label}</span>
            {text || '–'}
          </p>
        ) : (
          <Meter
            // oxlint-disable-next-line react/no-array-index-key
            key={`${label} ${index}`}
            label={label}
            percent={pct}
            detail={text}
            alarm={isTrouble(tone)}
          />
        ),
      )}
    </div>
  )
}

function Table({
  table: { columns, rows, empty },
  label,
}: {
  table: Part<'table'>
  label: string | undefined
}) {
  if (rows.length === 0) {
    return <p className="text-sm text-muted-foreground">{empty || 'There is nothing here.'}</p>
  }

  const classOf = (index: number) =>
    columns[index]?.align === 'end' ? 'lein-table-number' : undefined

  return (
    // What does not fit can be scrolled to, also from the keyboard.
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex
    <section className="overflow-x-auto" tabIndex={0} aria-label={label ?? 'Table'}>
      <table className="lein-table">
        <thead>
          <tr>
            {columns.map((column, index) => (
              // oxlint-disable-next-line react/no-array-index-key
              <th key={index} scope="col" className={classOf(index)}>
                {column.label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((cells, row) => (
            // oxlint-disable-next-line react/no-array-index-key
            <tr key={row}>
              {cells?.map(({ text, tone, url }, index) => (
                <td
                  // oxlint-disable-next-line react/no-array-index-key
                  key={index}
                  className={
                    [classOf(index), isTrouble(tone) && 'text-destructive']
                      .filter(Boolean)
                      .join(' ') || undefined
                  }
                >
                  <Text url={url}>{text}</Text>
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  )
}

function Chart({ chart, compact }: { chart: Part<'chart'>; compact: boolean }) {
  const { unit = '', times, series } = chart
  const [from, to] = [times[0], times.at(-1)]

  if (from === undefined || to === undefined || series.length === 0) {
    return <p className="text-sm text-muted-foreground">There is nothing to draw yet.</p>
  }

  return (
    <div className="grid min-w-0 gap-4">
      {series.map(({ label, values }, index) => (
        <Line
          // oxlint-disable-next-line react/no-array-index-key
          key={`${label} ${index}`}
          label={label}
          times={times}
          values={values}
          from={from}
          to={to}
          unit={unit}
          height={compact ? COMPACT_CHART_HEIGHT : CHART_HEIGHT}
        />
      ))}
    </div>
  )
}

interface LineProps {
  label: string
  times: number[]
  values: (number | null)[]
  from: number
  to: number
  unit: string
  height: number
}

function Line({ label, times, values, from, to, unit, height }: LineProps) {
  const data = useMemo(() => ({ times, values }), [times, values])

  return (
    <div className="grid min-w-0 gap-1">
      <span className="text-xs text-muted-foreground" aria-hidden>
        {label}
      </span>
      <TimeSeriesChart
        label={`${label}, times in UTC`}
        data={data}
        from={from}
        to={to}
        format={formatIn(unit)}
        height={height}
      />
    </div>
  )
}

function Notice({ notice: { text, tone } }: { notice: Part<'notice'> }) {
  return isTrouble(tone) ? (
    <div className="lein-notice lein-notice-danger" role="alert">
      <span className="break-words">{text}</span>
    </div>
  ) : (
    <div className="lein-notice">
      <span className="break-words">{text}</span>
    </div>
  )
}

function Facts({ facts }: { facts: Part<'facts'> }) {
  return (
    <dl className="lein-facts">
      {facts.map(({ label, value, url }, index) => (
        // oxlint-disable-next-line react/no-array-index-key
        <div key={`${label} ${index}`}>
          <dt>{label}</dt>
          <dd className="break-words">
            <Text url={url}>{value}</Text>
          </dd>
        </div>
      ))}
    </dl>
  )
}

function Actions({
  actions,
  busy,
  onAction,
}: {
  actions: UIAction[]
  busy: boolean
  onAction: (action: UIAction) => void
}) {
  return (
    <div className="flex flex-wrap gap-2">
      {actions.map((action, index) => (
        <button
          // oxlint-disable-next-line react/no-array-index-key
          key={`${action.action} ${index}`}
          type="button"
          className="lein-button lein-button-small"
          aria-busy={busy}
          onClick={() => onAction(action)}
        >
          {action.label}
        </button>
      ))}
    </div>
  )
}

function TabGroup({
  label,
  tabs,
  options,
}: {
  label: string
  tabs: Part<'tabs'>
  options: Omit<BlockRendererProps, 'blocks'>
}) {
  const prefix = useId()
  const [selected, setSelected] = useState('0')
  // The tabs may be others after the next poll.
  const current = tabs[Number(selected)] ? selected : '0'

  return (
    <Tabs
      label={label}
      prefix={prefix}
      tabs={tabs.map((tab, index) => ({ id: String(index), title: tab.label }))}
      selected={current}
      onSelect={setSelected}
    >
      <BlockRenderer blocks={tabs[Number(current)]?.blocks ?? []} {...options} />
    </Tabs>
  )
}
