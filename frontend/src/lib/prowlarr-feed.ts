export function isProwlarrFeed(value: string) {
  try {
    const url = new URL(value.trim())
    return (url.protocol === 'https:' || url.protocol === 'http:') &&
      !url.username && !url.password && !url.search && !url.hash && /\/[1-9]\d*\/api\/?$/.test(url.pathname)
  } catch {
    return false
  }
}
