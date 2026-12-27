import { describe, expect, it } from 'vitest'

import type { UpdateReport } from '~/api/client'
import { UpdateNotice } from '~/components/update-banner'
import { renderPage } from '~/lib/render.fixture'
import { jobOf, reportOf } from '~/lib/updates.fixture'

import { UpdatesTab } from './updates'

const render = (more: Partial<UpdateReport> = {}, mailConfigured = true) =>
  renderPage(<UpdatesTab updates={reportOf(more)} mailConfigured={mailConfigured} />)

describe('UpdatesTab', () => {
  it('offers the new version, with its notes', () => {
    const html = render()

    expect(html).toContain('Update to v1.1.0')
    expect(html).toContain('Update available')
    expect(html).toContain('published 2026-05-06 07:08 UTC')
    expect(html).toContain('<strong class="font-medium">Embeds</strong> are faster')
    expect(html).toContain('href="https://github.com/ada/ark/releases/tag/v1.1.0"')
    expect(html).not.toContain('No updater is set up')
    expect(html).not.toContain('role="alert"')
  })

  it('says how to update without an updater', () => {
    const html = render({ updater_configured: false, updater_reachable: false })

    expect(html).not.toContain('Update to v1.1.0')
    expect(html).toContain('No updater is set up')
    expect(html).toContain('ARK_UPDATER_TOKEN')
    expect(html).toContain('ARK_VERSION=1.1.0')
  })

  it('does not start what cannot be started', () => {
    const html = render({ updater_reachable: false, updater_error: 'it refuses the token' })

    expect(html).toContain('it refuses the token')
    expect(html).toMatch(/<button[^>]*aria-disabled="true"[^>]*>Update to v1\.1\.0/)
  })

  it('has nothing to offer when it is up to date', () => {
    const html = render({ current_version: '1.1.0', update_available: false })

    expect(html).toContain('Up to date')
    expect(html).not.toContain('Update to v')
  })

  it('shows a build of its own the latest release alone', () => {
    const html = render({ current_version: 'dev', update_available: false })

    expect(html).toContain('Own build')
    expect(html).toContain('The Ark 1.1.0')
    expect(html).not.toContain('Update to v')
  })

  it('says why a check failed, and that nothing is known', () => {
    const html = render({
      latest: undefined,
      update_available: false,
      check_error: 'GitHub is away',
    })

    expect(html).toContain('GitHub is away')
    expect(html).toContain('None known')
  })

  it('shows an update that is running', () => {
    const html = render({
      job: jobOf({ status: 'running', message: 'Pulling the images', log_tail: 'line one' }),
    })

    expect(html).toContain('Updating to 1.1.0')
    expect(html).toContain('Pulling the images')
    expect(html).toMatch(/<details open="">/)
    expect(html).toContain('line one')
    expect(html).toMatch(/<button[^>]*aria-disabled="true"[^>]*>Update to v1\.1\.0/)
  })

  it('shows how the last one ended', () => {
    const html = render({ job: jobOf({ status: 'rolled_back', message: '1.1.0 did not work' }) })

    expect(html).toContain('The update to 1.1.0 was rolled back')
    expect(html).toContain('1.1.0 did not work.')
    expect(html).toContain('border-destructive')
  })

  it('does not say twice that it worked', () => {
    const html = render({ job: jobOf({ status: 'succeeded', message: 'Updated to 1.1.0' }) })

    expect(html.match(/Updated to 1\.1\.0/g)).toHaveLength(1)
  })

  it('has the switches as they are', () => {
    const html = render(
      { notifications: { email_notify_available: false, email_notify_result: true } },
      false,
    )

    expect(html.match(/role="switch"/g)).toHaveLength(2)
    expect(html.match(/checked=""/g)).toHaveLength(1)
    expect(html).toContain('No mail server is set up yet')
  })

  it('says that it could not be loaded', () => {
    expect(renderPage(<UpdatesTab updates={null} mailConfigured />)).toContain('Reload the page')
  })
})

describe('UpdateNotice', () => {
  it('leads to the settings', () => {
    const html = renderPage(<UpdateNotice version="1.1.0" onDismiss={() => {}} />)

    expect(html).toContain('Update available (v1.1.0)')
    expect(html).toContain('href="/settings?tab=updates"')
    expect(html).toContain('Dismiss version 1.1.0')
  })
})
