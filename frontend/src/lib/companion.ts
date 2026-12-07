// Pure helpers for connecting the phone app: server addresses, the pairing link, and token expiry wording.

export type ServerURLResult = { url: string } | { error: string }

// The web app can be served under a base path, and the phone must use that same address.
export function defaultServerURL(origin: string, basePath = '/') {
  const base = basePath.replace(/^\/+|\/+$/g, '')
  const root = origin.replace(/\/+$/, '')
  return base ? `${root}/${base}` : root
}

// Accepts http(s) URLs with a host and no credentials, query, or fragment; drops a trailing slash and canonicalizes the base path.
export function normalizeServerURL(value: string): ServerURLResult {
  const trimmed = value.trim()
  if (!trimmed) return { error: 'Enter the address your phone will use to reach this server.' }
  const path = trimmed.replace(/^https?:\/\/[^/]*/i, '')
  if (/[\\\p{Cc}]/u.test(trimmed) || /\s/.test(trimmed.slice(0, trimmed.length - path.length))) {
    return { error: 'Remove spaces, control characters, and backslashes from the address.' }
  }
  let parsed: URL
  try {
    parsed = new URL(trimmed)
  } catch {
    return { error: 'Enter a full address, for example http://192.168.1.10:8080.' }
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return { error: 'Only http:// and https:// addresses work.' }
  }
  if (!parsed.hostname || path === trimmed) return { error: 'Enter a full address, for example http://192.168.1.10:8080.' }
  if (parsed.username || parsed.password || /^https?:\/\/[^/]*@/i.test(trimmed)) {
    return { error: 'Remove the user name and password from the address.' }
  }
  if (parsed.search || parsed.hash || trimmed.includes('?') || trimmed.includes('#')) {
    return { error: 'Remove the query string and fragment from the address.' }
  }
  if (parsed.port && Number(parsed.port) < 1) return { error: 'Use a port between 1 and 65535.' }
  // The supplied path is read before URL canonicalization can silently remove traversal segments.
  const segments = path.replace(/\/+$/, '').split('/').slice(1).map(pathSegment)
  if (segments.includes(null)) {
    return { error: 'Use a base path without empty, "." or ".." segments, encoded slashes, backslashes, or control characters.' }
  }
  return { url: `${parsed.protocol}//${parsed.host}${segments.map(segment => `/${segment}`).join('')}` }
}

// Matches the phone app's RFC 3986 rule: decoded segments are checked, unreserved escapes decoded, other escapes uppercased, and raw characters outside a segment's set encoded.
function pathSegment(segment: string) {
  try {
    const decoded = decodeURIComponent(segment)
    if (!decoded || decoded === '.' || decoded === '..' || /[/\\\p{Cc}]/u.test(decoded)) return null
    return segment.replace(/%([0-9a-f]{2})|[^]/giu, (match, hex?: string) => {
      const escaped = hex ? String.fromCharCode(parseInt(hex, 16)) : ''
      if (hex) return /[\w.~-]/.test(escaped) ? escaped : `%${hex.toUpperCase()}`
      return /[\w.~!$&'()*+,;=:@-]/.test(match) ? match : encodeURIComponent(match)
    })
  } catch {
    return null
  }
}

// Loopback and unspecified addresses only work on the server itself; a phone needs a LAN address or VPN hostname.
export function isLoopbackServerURL(value: string) {
  try {
    const host = new URL(value).hostname.toLowerCase()
    return host === 'localhost' || host.endsWith('.localhost') || /^127(\.\d+){3}$/.test(host) || host === '0.0.0.0' || host === '[::1]' || host === '[::]'
  } catch {
    return false
  }
}

// The phone app opens this link from the QR code; the single-use code stands in for a password.
export function pairingLink(serverURL: string, code: string) {
  return `constellarr://connect?server=${encodeURIComponent(serverURL)}&code=${encodeURIComponent(code)}`
}

// Shared token expiry wording for the API token list.
export function expiryLabel(value: string | null, now = Date.now()) {
  if (!value) return 'Never expires'
  const days = Math.ceil((Date.parse(value) - now) / 86_400_000)
  if (!Number.isFinite(days)) return 'No expiry date'
  if (days <= 0) return 'Expired'
  return `Expires in ${days} ${days === 1 ? 'day' : 'days'}`
}

// Tokens expiring within two weeks need attention; expired ones are errors.
export function expiryTone(value: string | null, now = Date.now()) {
  const days = value ? (Date.parse(value) - now) / 86_400_000 : Infinity
  return days <= 0 ? 'text-destructive' : days <= 14 ? 'text-signal' : undefined
}
