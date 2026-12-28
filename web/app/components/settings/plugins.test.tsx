import { describe, expect, it } from 'vitest'

import type { ExternalPluginBody, ExternalPluginList } from '~/api/client'
import { externalOf, hostOf } from '~/lib/external-plugins.fixture'
import { PluginsContext } from '~/lib/plugins-context'
import { pluginList } from '~/lib/plugins.fixture'
import { renderPage } from '~/lib/render.fixture'

import { PluginsTab } from './plugins'

const render = (
  plugins: Partial<ExternalPluginBody>[] = [],
  host: Partial<ExternalPluginList['host']> = {},
) =>
  renderPage(
    <PluginsContext value={pluginList()}>
      <PluginsTab external={{ host: hostOf(host), plugins: plugins.map(externalOf) }} />
    </PluginsContext>,
  )

const has = (html: string, action: string) => html.includes(`aria-label="${action} Weather"`)

describe('PluginsTab', () => {
  it('lists the plugins that come along, and what they can do', () => {
    const html = render()
    const builtin = html.slice(html.indexOf('Built-in plugins'))

    expect(builtin).toContain('proxmox')
    expect(builtin).toContain('ui blocks')
    expect(builtin).not.toContain('>Acme<')
    expect(html).toContain('None are installed.')
    expect(html).toContain('Upload bundle (.tar.gz)')
    expect(html).toContain('Scan directory')
  })

  it('shows one that runs', () => {
    const html = render([{}])

    expect(html).toContain('Running')
    expect(html).toContain('Sandboxed')
    expect(html).toContain('abcdef012345')
    expect(html).toContain('Not signed')
    expect(html).toContain('Last started 2026-01-02 03:04 UTC')
    expect(
      ['Enable', 'Disable', 'Restart', 'Uninstall'].map((action) => has(html, action)),
    ).toEqual([false, true, true, true])
  })

  it('cannot turn on what was not approved', () => {
    const html = render([{ status: 'pending_approval', enabled: false, approved_permissions: [] }])

    expect(html).toContain('Pending approval')
    expect(html).toContain('Review the permissions of Weather')
    expect(has(html, 'Enable')).toBe(false)
  })

  it('says why one does not run', () => {
    const html = render([
      { status: 'checksum_mismatch', enabled: false, last_error: 'its program is another one' },
    ])

    expect(html).toContain('Checksum mismatch')
    expect(html).toContain('its program is another one')
    expect(has(html, 'Enable')).toBe(true)
    expect(render([{ status: 'crashed' }])).toContain('Crashed')
    expect(render([{ status: 'signature_invalid' }])).toContain('Signature invalid')
    expect(render([{ status: 'stopped', enabled: false }])).toContain('Stopped')
  })

  it('warns where there is no sandbox', () => {
    const html = render([{ sandboxed: false, allow_unsandboxed: true }], {
      sandbox_available: false,
    })

    expect(html).toContain('This system cannot lock plugins in')
    expect(html).toContain('Unsandboxed')
    expect(render([{}])).not.toContain('Unsandboxed')
  })

  it('says what is missing without a directory', () => {
    const html = render([], { plugins_dir_configured: false })

    expect(html).toContain('ARK_PLUGINS_DIR')
    expect(html).not.toContain('Upload bundle')
  })

  it('says so when nothing could be loaded', () => {
    expect(renderPage(<PluginsTab external={null} />)).toContain('role="alert"')
  })
})
