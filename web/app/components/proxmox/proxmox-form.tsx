import type { ConnectorBody } from '~/api/client'
import { SecretField, type ConnectorForm } from '~/components/connectors/connector-dialog'
import { Field, textOf } from '~/components/form'
import { SwitchField } from '~/components/form-switch'

export const PROXMOX_FORM: ConnectorForm = {
  kind: 'proxmox',
  noun: 'cluster',
  fields: (connector) => <ProxmoxFields connector={connector} />,
  read: (form) => ({
    config: {
      base_url: textOf(form, 'base_url').trim(),
      tls_skip_verify: form.has('tls_skip_verify'),
      allow_power_actions: form.has('allow_power_actions'),
    },
    secret: {
      token_id: textOf(form, 'token_id').trim(),
      token_secret: textOf(form, 'token_secret').trim(),
    },
  }),
}

function ProxmoxFields({ connector }: { connector: ConnectorBody | null }) {
  const config = connector?.config ?? {}
  const saved = connector?.has_secret ?? false

  return (
    <>
      <Field
        label="Address"
        name="base_url"
        type="url"
        pattern="[hH][tT][tT][pP][sS]?://.+"
        title="Starts with http:// or https://"
        defaultValue={typeof config.base_url === 'string' ? config.base_url : ''}
        placeholder="https://pve.example.com:8006"
        hint="Any one node of the cluster, by its name or its address in the LAN or the tailnet."
        maxLength={2048}
        autoComplete="off"
        required
      />
      <div className="grid gap-4 sm:grid-cols-2">
        <Field
          label="Token ID"
          name="token_id"
          placeholder={saved ? 'Saved' : 'ark@pve!dashboard'}
          pattern="\s*[^\s:\/!=]+@[^\s:\/!=]+![^\s:\/!=]+\s*"
          title="user@realm!name"
          maxLength={1024}
          autoComplete="off"
          required={!saved}
        />
        <SecretField label="Token secret" name="token_secret" saved={saved} />
      </div>
      {saved && (
        <p className="-mt-2 text-xs text-muted-foreground">
          Leave both empty to keep the saved token. Another address, or another choice about the
          certificate, needs it again.
        </p>
      )}
      <SwitchField
        label="Accept any certificate"
        name="tls_skip_verify"
        defaultChecked={config.tls_skip_verify === true}
        hint="Proxmox signs its own unless it was given another. Anyone between here and there could then read the token."
      />
      <SwitchField
        label="Allow power actions"
        name="allow_power_actions"
        defaultChecked={config.allow_power_actions === true}
        hint="Lets this dashboard start and stop guests. The token needs the VM.PowerMgmt right for that."
      />
    </>
  )
}
