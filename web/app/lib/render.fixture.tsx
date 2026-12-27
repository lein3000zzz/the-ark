import type { ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { createMemoryRouter, RouterProvider } from 'react-router'

import type { ConnectorBody, SnapshotBody } from '~/api/client'

/** Renders as the server does, inside a page. */
export function renderPage(element: ReactNode, address = '/'): string {
  const router = createMemoryRouter([{ path: '/', element }], { initialEntries: [address] })

  return renderToStaticMarkup(<RouterProvider router={router} />)
}

export const connectorOf = (more: Partial<ConnectorBody> = {}): ConnectorBody => ({
  id: 'c1',
  kind: 'proxmox',
  name: 'Home',
  enabled: true,
  config: {},
  has_secret: true,
  poll_interval_sec: 30,
  last_status: 'ok',
  last_error: '',
  last_polled_at: '2026-01-02T03:04:05Z',
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
  ...more,
})

export const snapshotOf = (payload: object): SnapshotBody => ({
  status: 'ok',
  latency_ms: 5,
  payload: { ...payload },
  recorded_at: '2026-01-02T03:04:05Z',
})
