// The Clipboard API exists only on HTTPS and localhost, so plain-HTTP LAN addresses copy through a hidden textarea.
export async function copyText(value: string) {
  try {
    await navigator.clipboard.writeText(value)
    return
  } catch {
    // Falls through to the legacy copy below.
  }
  const focused = document.activeElement instanceof HTMLElement ? document.activeElement : null
  const area = document.createElement('textarea')
  area.value = value
  area.readOnly = true
  area.style.cssText = 'position:fixed;top:0;left:-9999px;opacity:0'
  // Next to the focused control, so it stays inside an open modal dialog.
  ;(focused?.parentElement ?? document.body).append(area)
  let copied: boolean
  try {
    area.select()
    copied = document.execCommand('copy')
  } finally {
    area.remove()
    focused?.focus()
  }
  if (!copied) throw new Error('The browser blocked copying.')
}
