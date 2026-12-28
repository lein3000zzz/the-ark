import type { ExternalPluginBody, ExternalPluginList } from '~/api/client'

export const externalOf = (more: Partial<ExternalPluginBody> = {}): ExternalPluginBody => ({
  id: 'weather',
  name: 'Weather',
  version: '1.2.0',
  description: 'How it is outside.',
  category: 'connector',
  sha256: 'abcdef0123456789'.repeat(4),
  signed: false,
  requested_permissions: ['network:outbound', 'secrets:read'],
  approved_permissions: ['network:outbound', 'secrets:read'],
  enabled: true,
  status: 'running',
  last_error: '',
  allow_unsandboxed: false,
  sandboxed: true,
  last_started_at: '2026-01-02T03:04:05Z',
  installed_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
  ...more,
})

export const hostOf = (
  more: Partial<ExternalPluginList['host']> = {},
): ExternalPluginList['host'] => ({
  plugins_dir_configured: true,
  sandbox_available: true,
  signature_required: false,
  max_bundle_bytes: 50 * 1024 * 1024,
  ...more,
})
