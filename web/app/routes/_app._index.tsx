import { LayoutGrid, Plus } from 'lucide-react'
import { useState } from 'react'
import { useSearchParams } from 'react-router'

import { createServerClient, type WidgetBody } from '~/api/client'
import { Bookmarks } from '~/components/widgets/bookmarks'
import { ConnectorSummary } from '~/components/widgets/connector-summary'
import { PluginWidget } from '~/components/widgets/plugin-widget'
import { SystemHealth } from '~/components/widgets/system-health'
import { AddWidgetDialog, EditWidgetDialog } from '~/components/widgets/widget-dialogs'
import { WidgetGrid } from '~/components/widgets/widget-grid'
import { NO_STORE } from '~/lib/cache'
import { EDIT_PARAM } from '~/lib/edit-layout'
import { sharePath } from '~/lib/embeds'
import { fetchOverview, groupBookmarks, LIVE_PARTS } from '~/lib/overview'
import { usePlugins } from '~/lib/plugins-context'
import { useOverview } from '~/lib/use-overview'
import { groupOf } from '~/lib/widgets'

import type { Route } from './+types/_app._index'

export const meta: Route.MetaFunction = () => [{ title: 'Overview · The Ark' }]

export const headers: Route.HeadersFunction = () => NO_STORE

/** Whether the visitor may see this is up to the layout. Without a session, most of it is null. */
export function loader({ request }: Route.LoaderArgs) {
  return fetchOverview(createServerClient(request))
}

type Open = { what: 'add' } | { what: 'edit'; id: string } | null

export default function Overview({ loaderData }: Route.ComponentProps) {
  const { data, reload } = useOverview(loaderData)
  const [params, setParams] = useSearchParams()
  const [open, setOpen] = useState<Open>(null)
  const plugins = usePlugins()
  const { health, installation, widgets, bookmarks, connectors, summaries } = data
  const systems = { connectors, summaries }
  const editing = params.has(EDIT_PARAM)
  const edited = open?.what === 'edit' && widgets?.find(({ id }) => id === open.id)

  function toggleEditing() {
    setParams(editing ? {} : { [EDIT_PARAM]: '1' }, {
      replace: true,
      preventScrollReset: true,
      defaultShouldRevalidate: false,
    })
  }

  function render(widget: WidgetBody) {
    switch (widget.kind) {
      case 'system_health':
        return <SystemHealth health={health} installation={installation} config={widget.config} />
      case 'bookmarks':
        return (
          <Bookmarks
            bookmarks={bookmarks}
            group={groupOf(widget)}
            config={widget.config}
            editing={editing}
            onChanged={() => reload(['bookmarks'])}
          />
        )
      case 'connector_summary':
        return <ConnectorSummary {...systems} config={widget.config} />
      default:
        return <PluginWidget widget={widget} {...systems} />
    }
  }

  return (
    <div className="grid gap-6">
      <header className="flex flex-wrap items-center justify-between gap-4">
        <h1 className="text-2xl font-medium">Overview</h1>
        <div className="flex flex-wrap gap-2">
          {editing && (
            <button type="button" className="lein-button" onClick={() => setOpen({ what: 'add' })}>
              <Plus size={14} aria-hidden />
              Add widget
            </button>
          )}
          <button
            type="button"
            className={`lein-button ${editing ? 'lein-button-primary' : ''}`}
            aria-pressed={editing}
            onClick={toggleEditing}
          >
            <LayoutGrid size={14} aria-hidden />
            {editing ? 'Done' : 'Edit layout'}
          </button>
        </div>
      </header>

      {!widgets && (
        <div className="lein-notice lein-notice-danger" role="alert">
          <b>The overview could not be loaded</b>
          <span>
            <button
              type="button"
              className="lein-button lein-button-small mt-2"
              onClick={() => void reload(LIVE_PARTS)}
            >
              Try again
            </button>
          </span>
        </div>
      )}

      {widgets?.length === 0 && (
        <div className="lein-notice">
          <b>There is nothing here yet</b>
          <span>
            <button
              type="button"
              className="lein-button lein-button-small mt-2"
              onClick={() => setOpen({ what: 'add' })}
            >
              Add widget
            </button>
          </span>
        </div>
      )}

      {widgets && (
        <WidgetGrid
          widgets={widgets}
          editing={editing}
          render={render}
          onEdit={({ id }) => setOpen({ what: 'edit', id })}
          shareAt={(widget) => sharePath(widget, connectors, plugins)}
          reload={() => reload(['widgets'])}
        />
      )}

      {open?.what === 'add' && (
        <AddWidgetDialog onClose={() => setOpen(null)} onSaved={() => void reload(['widgets'])} />
      )}
      {edited && (
        <EditWidgetDialog
          widget={edited}
          groups={groupBookmarks(bookmarks ?? []).map(([name]) => name)}
          connectors={connectors}
          onClose={() => setOpen(null)}
          // It may show more of its connectors now than was kept of them.
          onSaved={() => void reload(['widgets', 'summaries'])}
        />
      )}
    </div>
  )
}
