import { isRouteErrorResponse, Link, useLocation } from 'react-router'

import { EMBED_PREFIX } from '~/lib/embed'

export function ErrorNotice({ error }: { error: unknown }) {
  const { pathname } = useLocation()
  const missing = isRouteErrorResponse(error) && error.status === 404

  return (
    <div className="grid justify-items-start gap-4">
      <div className="lein-notice lein-notice-danger w-full" role="alert">
        <b>{missing ? 'Page not found' : 'Something went wrong'}</b>
        {missing ? 'There is nothing at this address.' : 'Reload the page to try again.'}
      </div>
      {/* Not in a frame: other sites may show the widgets, but not the dashboard. */}
      {!pathname.startsWith(EMBED_PREFIX) && (
        <Link className="lein-button" to="/">
          Back to the overview
        </Link>
      )}
    </div>
  )
}
