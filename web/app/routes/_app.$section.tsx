import { data } from 'react-router'

import { ErrorNotice } from '~/components/error-notice'

import type { Route } from './+types/_app.$section'

export const meta: Route.MetaFunction = () => [{ title: 'Not found · The Ark' }]

/** Every address without a page, so that the navigation is there to leave it by. */
export function loader() {
  throw data(null, { status: 404 })
}

export default function Missing() {
  return null
}

export function ErrorBoundary({ error }: Route.ErrorBoundaryProps) {
  return <ErrorNotice error={error} />
}
