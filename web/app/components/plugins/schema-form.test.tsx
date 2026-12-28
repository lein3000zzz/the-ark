import { describe, expect, it } from 'vitest'

import type { PluginField } from '~/api/client'
import { fieldOf, pluginOf } from '~/lib/plugins.fixture'
import { connectorOf, renderPage } from '~/lib/render.fixture'

import { readFields, schemaForm } from './schema-form'

const fields: PluginField[] = [
  fieldOf({ key: 'address', type: 'url', required: true, placeholder: 'https://acme.example.com' }),
  fieldOf({ key: 'name', label: 'Name <b>', help: 'What it is called.' }),
  fieldOf({ key: 'limit', label: 'Limit', type: 'number', default: 5 }),
  fieldOf({ key: 'allow_restart', label: 'Allow restarts', type: 'boolean', default: true }),
  fieldOf({
    key: 'zone',
    label: 'Zone',
    type: 'select',
    default: 'north',
    options: [
      { value: 'north', label: 'North' },
      { value: 'south', label: 'South' },
    ],
  }),
  fieldOf({ key: 'note', label: 'Note', type: 'textarea' }),
  fieldOf({ key: 'rules', label: 'Rules', type: 'json' }),
]
const plugin = pluginOf({
  config_schema: fields,
  secret_schema: [
    fieldOf({ key: 'user', label: 'User' }),
    fieldOf({ key: 'token', label: 'Token', type: 'secret', required: true, secret: true }),
    fieldOf({ key: 'pem', label: 'Private key', type: 'textarea', secret: true }),
  ],
})
const form = schemaForm(plugin)

const inputOf = (html: string, name: string): string =>
  html.match(
    new RegExp(`<(input|textarea|select)[^>]*name="${name.replace('.', '\\.')}"[^>]*>`),
  )?.[0] ?? ''

function filled(values: Record<string, string>): FormData {
  const data = new FormData()

  for (const [name, value] of Object.entries(values)) {
    data.set(name, value)
  }

  return data
}

describe('a form made from a schema', () => {
  it('has an input for every field, by its type', () => {
    const html = renderPage(form.fields(null))

    expect(form.kind).toBe('acme')
    expect(inputOf(html, 'config.address')).toMatch(/type="url".*required|required.*type="url"/)
    expect(inputOf(html, 'config.limit')).toContain('type="number"')
    expect(inputOf(html, 'config.limit')).toContain('value="5"')
    expect(inputOf(html, 'config.allow_restart')).toContain('checked')
    expect(html).toContain('<option value="north" selected="">North</option>')
    expect(inputOf(html, 'config.note')).toContain('<textarea')
    expect(inputOf(html, 'config.rules')).toContain('<textarea')
    expect(html).toContain('What it is called.')
    expect(html).toContain('Name &lt;b&gt;')
    expect(html).not.toContain('Name <b>')
  })

  it('shows what was saved, and never a secret', () => {
    const connector = connectorOf({
      kind: 'acme',
      has_secret: true,
      config: {
        address: 'https://saved.example.com',
        limit: 7,
        allow_restart: false,
        zone: 'south',
        rules: [{ a: 1 }],
        token: 'hunter2',
      },
    })
    const html = renderPage(form.fields(connector))

    expect(inputOf(html, 'config.address')).toContain('value="https://saved.example.com"')
    expect(inputOf(html, 'config.limit')).toContain('value="7"')
    expect(inputOf(html, 'config.allow_restart')).not.toContain('checked')
    expect(html).toContain('<option value="south" selected="">South</option>')
    expect(html).toContain('&quot;a&quot;: 1')
    expect(html).not.toContain('hunter2')

    // All of them or none: one that is left out would be gone.
    expect(html).toContain('Enter new ones')

    for (const name of ['secret.user', 'secret.token', 'secret.pem']) {
      expect(inputOf(html, name)).toBe('')
    }
  })

  it('hides credentials while they are typed, and asks for those that are needed', () => {
    const html = renderPage(form.fields(null))

    expect(inputOf(html, 'secret.token')).toContain('type="password"')
    expect(inputOf(html, 'secret.token')).toContain('required')
    expect(inputOf(html, 'secret.token')).toContain('autoComplete="off"')
    expect(inputOf(html, 'secret.user')).toContain('type="text"')
    expect(inputOf(html, 'secret.pem')).toContain('<textarea')
  })

  it('reads each field as what it is', () => {
    const data = filled({
      name: 'not a field of the plugin',
      'config.address': ' https://acme.example.com ',
      'config.limit': '1.5',
      'config.allow_restart': 'on',
      'config.zone': 'south',
      'config.note': 'one\ntwo ',
      'config.rules': '[{"a": null}]',
      $credentials: '1',
      'secret.token': ' x ',
      'secret.pem': 'a\nb\n',
    })

    expect(form.read(data)).toEqual({
      config: {
        address: 'https://acme.example.com',
        limit: 1.5,
        allow_restart: true,
        zone: 'south',
        note: 'one\ntwo ',
        rules: [{ a: null }],
      },
      secret: { token: 'x', pem: 'a\nb\n' },
    })
  })

  it('leaves out what is empty, so that saved credentials stay', () => {
    expect(form.read(filled({ 'config.limit': '' }))).toEqual({
      config: { allow_restart: false },
      secret: {},
    })
  })

  it('takes credentials of every type, and keeps the saved ones whole', () => {
    const typed = schemaForm(
      pluginOf({
        secret_schema: [
          fieldOf({ key: 'use_tls', label: 'TLS', type: 'boolean' }),
          fieldOf({ key: 'port', label: 'Port', type: 'number' }),
          fieldOf({ key: 'mode', type: 'select', options: [{ value: 'a', label: 'A' }] }),
        ],
      }),
    )
    const html = renderPage(typed.fields(null))

    expect(inputOf(html, 'secret.use_tls')).toContain('role="switch"')
    expect(inputOf(html, 'secret.port')).toContain('type="number"')
    expect(inputOf(html, 'secret.mode')).toContain('<select')
    expect(html).toContain('$credentials')

    // A switch that is off must not look like new credentials.
    expect(typed.read(filled({})).secret).toEqual({})
    expect(typed.read(filled({ $credentials: '1', 'secret.port': '25' })).secret).toEqual({
      use_tls: false,
      port: 25,
    })
  })

  it('offers nothing for a choice that is not needed', () => {
    const options = [{ value: 'south', label: 'South' }]
    const zone = (more: object) =>
      renderPage(
        schemaForm(
          pluginOf({ config_schema: [fieldOf({ key: 'zone', type: 'select', options, ...more })] }),
        ).fields(connectorOf({ kind: 'acme', config: { zone: 'south' } })),
      )

    expect(zone({})).toContain('<option value="">None</option>')
    expect(zone({ required: true })).not.toContain('<option value="">')
    expect(zone({ default: 'south' })).not.toContain('<option value="">')
  })

  it('leaves it to the API to refuse what is no JSON', () => {
    const rules = [fieldOf({ key: 'rules', type: 'json' })]

    expect(readFields(filled({ 'x.rules': '{' }), rules, 'x.')).toEqual({ rules: '{' })
  })
})
