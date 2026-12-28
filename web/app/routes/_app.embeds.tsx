import { Plus } from 'lucide-react'
import { useState, useSyncExternalStore } from 'react'
import { useSearchParams } from 'react-router'

import { createServerClient } from '~/api/client'
import { EmbedDialog } from '~/components/embeds/embed-dialog'
import { EmbedList } from '~/components/embeds/embed-list'
import { EmbedPreview } from '~/components/embeds/embed-preview'
import { ErrorNotice } from '~/components/error-notice'
import { NO_STORE } from '~/lib/cache'
import { draftOf, EMBEDS_PARTS, fetchEmbedsPage } from '~/lib/embeds'
import { usePlugins } from '~/lib/plugins-context'
import { useEmbeds } from '~/lib/use-embeds'

import type { Route } from './+types/_app.embeds'

export const meta: Route.MetaFunction = () => [{ title: 'Embeds · The Ark' }]

export const headers: Route.HeadersFunction = () => NO_STORE

/** Whether the visitor may see this is up to the layout. Without a session, most of it is null. */
export function loader({ request }: Route.LoaderArgs) {
  return fetchEmbedsPage(createServerClient(request))
}

const never = () => () => {}

type Open = { what: 'new' } | { what: 'edit'; id: string } | null

export default function EmbedsPage({ loaderData }: Route.ComponentProps) {
  const { data, reload } = useEmbeds(loaderData.data)
  const [params, setParams] = useSearchParams()
  const [open, setOpen] = useState<Open>(null)
  const [chosen, setChosen] = useState<string | null>(null)
  // Empty on the server, which also has no page to open a dialog on.
  const origin = useSyncExternalStore(
    never,
    () => window.location.origin,
    () => '',
  )
  const { embeds } = data
  const plugins = usePlugins()
  const draft = origin ? draftOf(params, plugins) : null
  const edited = open?.what === 'edit' && embeds?.find(({ id }) => id === open.id)
  const shown = embeds?.find(({ id }) => id === chosen) ?? embeds?.[0]
  const base = loaderData.publicUrl?.replace(/\/+$/, '') || origin

  function close() {
    setOpen(null)

    // Or the dialog would open again with the next look at this address.
    if (params.size > 0) {
      setParams({}, { replace: true, preventScrollReset: true, defaultShouldRevalidate: false })
    }
  }

  const add = (
    <button type="button" className="lein-button" onClick={() => setOpen({ what: 'new' })}>
      <Plus size={14} aria-hidden />
      New embed
    </button>
  )

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
      <header className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-medium">Embeds</h1>
          <p className="mt-1 text-sm text-muted-foreground">
            Widgets and badges for other pages. Whoever has the address of one sees it, and nothing
            else.
          </p>
        </div>
        {embeds && embeds.length > 0 && add}
      </header>

      {Object.values(data).includes(null) && (
        <div className="lein-notice lein-notice-danger" role="alert">
          <b>
            {embeds
              ? 'Some of what the embeds are about could not be loaded'
              : 'The embeds could not be loaded'}
          </b>
          <span>
            <button
              type="button"
              className="lein-button lein-button-small mt-2"
              onClick={() => void reload(EMBEDS_PARTS)}
            >
              Try again
            </button>
          </span>
        </div>
      )}

      {embeds?.length === 0 && (
        <div className="grid max-w-2xl justify-items-start gap-4">
          <div className="lein-notice w-full">
            <b>There are no embeds yet</b>
            Put a part of the dashboard into your notes, a README or a status page. Names and
            addresses stay hidden unless you say otherwise.
          </div>
          {add}
        </div>
      )}

      {embeds && embeds.length > 0 && (
        <div className="grid grid-cols-[minmax(0,1fr)] items-start gap-6 xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
          <EmbedList
            embeds={embeds}
            data={data}
            selected={shown?.id}
            onSelect={setChosen}
            onEdit={(id) => setOpen({ what: 'edit', id })}
            onChanged={() => void reload(['embeds'])}
          />
          {shown && <EmbedPreview embed={shown} base={base} />}
        </div>
      )}

      {embeds && (open?.what === 'new' || (draft && !open)) && (
        <EmbedDialog
          embed={null}
          draft={draft}
          data={data}
          onClose={close}
          onSaved={({ id }) => {
            setChosen(id)
            void reload(['embeds'])
          }}
        />
      )}
      {edited && (
        <EmbedDialog
          embed={edited}
          data={data}
          onClose={close}
          onSaved={({ id }) => {
            setChosen(id)
            void reload(['embeds'])
          }}
        />
      )}
    </div>
  )
}

export function ErrorBoundary({ error }: Route.ErrorBoundaryProps) {
  return <ErrorNotice error={error} />
}
