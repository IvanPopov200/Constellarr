// Matches the backend's Jellyfin credential URL rule using the raw authority host before browser URL normalization rewrites shorthand/octal/hex IPs.
export function isPublicCleartextHTTP(raw: string): boolean {
  const trimmed = raw.trim()
  if (!trimmed) return false
  const host = extractRawHTTPHost(trimmed)
  if (!host) return false
  return !isPrivateHost(host)
}

function extractRawHTTPHost(raw: string): string | null {
  const match = /^([a-z][a-z0-9+.-]*):\/\/([^/?#]*)/i.exec(raw)
  if (!match || match[1].toLowerCase() !== 'http') return null
  let authority = match[2]
  if (/\s/.test(authority)) return null
  const at = authority.lastIndexOf('@')
  if (at >= 0) authority = authority.slice(at + 1)
  if (!authority) return null
  if (authority.startsWith('[')) {
    const end = authority.indexOf(']')
    if (end <= 1) return null
    const rest = authority.slice(end + 1)
    if (rest && !/^:\d*$/.test(rest)) return null
    return authority.slice(0, end + 1)
  }
  const colon = authority.indexOf(':')
  if (colon >= 0) {
    if (!/^\d*$/.test(authority.slice(colon + 1))) return null
    authority = authority.slice(0, colon)
  }
  return authority || null
}

function isPrivateHost(rawHost: string): boolean {
  const host = rawHost.toLowerCase()
  if (host.startsWith('[') && host.endsWith(']')) {
    return isPrivateIPv6(host.slice(1, -1))
  }
  const ipv4 = parseIPv4(host)
  if (ipv4) return isPrivateIPv4(ipv4)
  if (!host.includes('.')) return isSingleLabelHost(host)
  const trimmed = host.endsWith('.') ? host.slice(0, -1) : host
  if (trimmed === 'localhost') return true
  return hasValidSuffix(trimmed, '.local') || hasValidSuffix(trimmed, '.ts.net') || hasValidSuffix(trimmed, '.localhost')
}

function parseIPv4(host: string): [number, number, number, number] | null {
  const parts = host.split('.')
  if (parts.length !== 4) return null
  const octets: number[] = []
  for (const part of parts) {
    if (!/^(0|[1-9]\d{0,2})$/.test(part)) return null
    const value = Number(part)
    if (value > 255) return null
    octets.push(value)
  }
  return [octets[0], octets[1], octets[2], octets[3]]
}

function isPrivateIPv4([a, b]: [number, number, number, number]): boolean {
  return (
    a === 10 ||
    a === 127 ||
    (a === 172 && b >= 16 && b <= 31) ||
    (a === 192 && b === 168) ||
    (a === 100 && b >= 64 && b <= 127)
  )
}

function isPrivateIPv6(raw: string): boolean {
  const groups = parseIPv6(raw.split('%')[0])
  if (!groups) return false
  const isLoopback = groups.slice(0, 7).every(g => g === 0) && groups[7] === 1
  if (isLoopback) return true
  if ((groups[0] & 0xfe00) === 0xfc00) return true
  if ((groups[0] & 0xffc0) === 0xfe80) return true
  if (groups.slice(0, 5).every(g => g === 0) && groups[5] === 0xffff) {
    return isPrivateIPv4([groups[6] >> 8, groups[6] & 0xff, groups[7] >> 8, groups[7] & 0xff])
  }
  return false
}

function parseIPv6(addr: string): number[] | null {
  const halves = addr.split('::')
  if (halves.length > 2) return null
  const parseSide = (side: string): number[] | null => {
    if (!side) return []
    const out: number[] = []
    const parts = side.split(':')
    for (let i = 0; i < parts.length; i++) {
      const part = parts[i]
      if (i === parts.length - 1 && part.includes('.')) {
        const ipv4 = parseIPv4(part)
        if (!ipv4) return null
        out.push((ipv4[0] << 8) | ipv4[1], (ipv4[2] << 8) | ipv4[3])
      } else if (/^[0-9a-f]{1,4}$/.test(part)) {
        out.push(parseInt(part, 16))
      } else {
        return null
      }
    }
    return out
  }
  const left = parseSide(halves[0])
  const right = halves.length === 2 ? parseSide(halves[1]) : []
  if (!left || !right) return null
  if (halves.length === 1) return left.length === 8 ? left : null
  const missing = 8 - (left.length + right.length)
  if (missing < 1) return null
  return [...left, ...Array<number>(missing).fill(0), ...right]
}

function isSingleLabelHost(label: string): boolean {
  if (!validLabel(label, true)) return false
  if (!/[a-z]/.test(label)) return false
  if (/^0x[0-9a-f]+$/.test(label)) return false
  return true
}

function hasValidSuffix(host: string, suffix: string): boolean {
  if (!host.endsWith(suffix) || host.length <= suffix.length) return false
  return host.slice(0, -suffix.length).split('.').every(label => validLabel(label, false))
}

function validLabel(label: string, allowUnderscore: boolean): boolean {
  if (!label || label.length > 63 || label.startsWith('-') || label.endsWith('-')) return false
  return (allowUnderscore ? /^[a-z0-9_-]+$/ : /^[a-z0-9-]+$/).test(label)
}
