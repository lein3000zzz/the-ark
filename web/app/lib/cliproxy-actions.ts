import {
  namesAccount,
  type CLIProxyAccount,
  type CLIProxyAction,
  type CLIProxySwitch,
} from './cliproxy'

/** Something to do with a proxy, and how to talk about it. */
export interface Intent {
  body: CLIProxyAction
  /** What the button says. */
  label: string
  /** The account it is about, or nothing. */
  about?: string
  /** What to say once it is done, if the proxy says nothing itself. */
  done: string
  /** What to ask before. Without it, it is done at once. */
  question?: { text: string; danger?: boolean }
}

/** What the parts of the page can do with the proxy. */
export interface ProxyActions {
  /** Why nothing can be changed, or null if it can. Quotas and models can be read again anyway. */
  readOnly: string | null
  /** What is being done now. */
  running: CLIProxyAction | null
  /** Does it, or asks first. Says whether it was done. */
  act: (intent: Intent) => Promise<boolean>
}

export const isRunning = ({ running }: ProxyActions, { body }: Intent): boolean =>
  running !== null && JSON.stringify(running) === JSON.stringify(body)

export const refreshQuota = (account?: CLIProxyAccount): Intent => ({
  body: { action: 'refresh_quota', ...(account && { auth_index: account.auth_index }) },
  label: account ? 'Refresh' : 'Refresh quotas',
  about: account?.label,
  done: 'The quota was asked for.',
})

export const refreshModels = (): Intent => ({
  body: { action: 'refresh_models' },
  label: 'Refresh models',
  done: 'The proxy has loaded its catalogs again.',
})

export const resetCooldown = (account: CLIProxyAccount): Intent => ({
  body: { action: 'reset_cooldown', auth_index: account.auth_index },
  label: 'Reset cooldown',
  about: account.label,
  done: 'It gets requests again.',
  question: {
    text: 'It gets requests again at once. If its provider still refuses them, it soon waits anew.',
  },
})

/** Without a plugin, the proxy finds out by itself who can do it. One without a name goes without saying. */
export const resetQuota = (
  account: CLIProxyAccount,
  plugin?: { id: string; name: string },
): Intent => ({
  body: {
    action: 'reset_quota',
    auth_index: account.auth_index,
    ...(plugin && { plugin_id: plugin.id }),
  },
  label: plugin?.name ? `Reset quota (${plugin.name})` : 'Reset quota',
  about: account.label,
  done: 'The provider has reset the quota.',
  question: {
    text: 'The provider is asked to start the quota over. Some allow that only so many times, or charge for it. This cannot be undone.',
    danger: true,
  },
})

/** Turns an account on or off, and with it the others that the proxy keeps in the same file. */
export function setStatus(
  account: CLIProxyAccount,
  disabled: boolean,
  others: CLIProxyAccount[] = [],
): Intent {
  const all = others.length > 0
  const names = others.map(({ label }) => label).join(', ')
  const effect = disabled
    ? 'It gets no more requests until someone enables it again.'
    : 'It gets requests again.'
  const shared = `The proxy keeps it in one file with ${names}, and turns all of them ${disabled ? 'off' : 'on'} together.`
  const gone =
    'It gets no more requests. As a key from the config of the proxy, it is also no longer listed, so it can only be turned on again there.'
  const text = [disabled && account.runtime_only ? gone : effect, all && shared]
    .filter(Boolean)
    .join(' ')

  return {
    body: { action: 'set_credential_status', ...namesAccount(account), disabled },
    label: disabled ? 'Disable' : 'Enable',
    about: account.label,
    done: disabled ? 'It gets no more requests.' : 'It gets requests again.',
    ...((disabled || all) && { question: { text, danger: disabled } }),
  }
}

export const verify = (account: CLIProxyAccount): Intent => ({
  body: { action: 'verify_credential', ...namesAccount(account) },
  label: 'Verify',
  about: account.label,
  done: 'A request went through this account.',
  question: {
    text: 'A small request is sent through this account, which takes a bit of its quota.',
  },
})

export const refreshCredentials = (): Intent => ({
  body: { action: 'refresh_credentials' },
  label: 'Renew tokens',
  done: 'The tokens were renewed.',
  question: { text: 'The tokens of all accounts that someone signed in to are renewed at once.' },
})

export const setSwitch = (key: CLIProxySwitch, title: string, value: boolean): Intent => ({
  body: { action: 'set_switch', key, value },
  label: title,
  done: value ? 'It is on now.' : 'It is off now.',
})
