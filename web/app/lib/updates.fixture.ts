import type { UpdateJobBody, UpdateReport } from '~/api/client'

export const jobOf = (more: Partial<UpdateJobBody> = {}): UpdateJobBody => ({
  status: 'idle',
  target_version: '1.1.0',
  previous_version: '1.0.0',
  message: '',
  log_tail: '',
  ...more,
})

/** An installation of 1.0.0 with an updater, while 1.1.0 is out. */
export const reportOf = (more: Partial<UpdateReport> = {}): UpdateReport => ({
  current_version: '1.0.0',
  update_available: true,
  latest: {
    version: '1.1.0',
    tag: 'v1.1.0',
    title: 'The Ark 1.1.0',
    notes: '## New\n* **Embeds** are faster',
    html_url: 'https://github.com/ada/ark/releases/tag/v1.1.0',
    published_at: '2026-05-06T07:08:09Z',
  },
  last_checked_at: '2026-05-07T07:08:09Z',
  updater_configured: true,
  updater_reachable: true,
  job: jobOf({ target_version: '', previous_version: '' }),
  notifications: { email_notify_available: true, email_notify_result: true },
  ...more,
})
