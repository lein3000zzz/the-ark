/**
 * Copies a text, and says whether that worked. Browsers offer the clipboard on HTTPS only, and
 * a dashboard at a tailnet address often has none, so there is an older way for that.
 */
export async function copyText(text: string): Promise<boolean> {
  if (navigator.clipboard) {
    try {
      await navigator.clipboard.writeText(text)

      return true
    } catch {
      // Not allowed here. The other way may be.
    }
  }

  const opener = document.activeElement
  const field = document.createElement('textarea')

  field.value = text
  field.readOnly = true
  field.style.position = 'fixed'
  field.style.opacity = '0'
  document.body.append(field)
  field.select()

  try {
    return document.execCommand('copy')
  } catch {
    return false
  } finally {
    field.remove()

    if (opener instanceof HTMLElement) {
      opener.focus({ preventScroll: true })
    }
  }
}
