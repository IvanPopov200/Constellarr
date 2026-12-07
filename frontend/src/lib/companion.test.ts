import { defaultServerURL, expiryLabel, isLoopbackServerURL, normalizeServerURL, pairingLink } from './companion.ts'

// Runs with `node --test src/lib/companion.test.ts`; covers the pure helpers behind the Connect a phone page.

function expectURL(value: string, expected: string) {
  const result = normalizeServerURL(value)
  if (!('url' in result)) {
    throw new Error(`expected ${JSON.stringify(value)} to normalize, got: ${result.error}`)
  }
  if (result.url !== expected) {
    throw new Error(`expected ${JSON.stringify(value)} to become ${expected}, got ${result.url}`)
  }
}

function expectRejected(value: string, fragment: string) {
  const result = normalizeServerURL(value)
  if ('url' in result) {
    throw new Error(`expected ${JSON.stringify(value)} to be rejected, got ${result.url}`)
  }
  if (!result.error.includes(fragment)) {
    throw new Error(
      `expected the rejection of ${JSON.stringify(value)} to mention ${JSON.stringify(fragment)}, got ${JSON.stringify(result.error)}`,
    )
  }
}

function expectEqual(actual: unknown, expected: unknown, what: string) {
  if (JSON.stringify(actual) !== JSON.stringify(expected)) {
    throw new Error(`${what}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`)
  }
}

expectURL('  http://192.168.1.10:8080/  ', 'http://192.168.1.10:8080')
expectURL('HTTP://HOST/App/', 'http://host/App')
expectURL('http://host/app///', 'http://host/app')
expectURL('https://media.example.com:8443/constellarr/', 'https://media.example.com:8443/constellarr')
expectURL('http://host:80/', 'http://host')

expectRejected('', 'address')
expectRejected('media.example.com:8080', 'http')
expectRejected('ftp://host', 'http')
expectRejected('constellarr://connect?server=http%3A%2F%2Fhost', 'http')
expectRejected('http://host:99999', 'full address')
expectRejected('http://user@host:8080', 'user name')
expectRejected('http://user:secret@host:8080', 'user name')
expectRejected('http://host:8080/?x=1', 'query')
expectRejected('http://host:8080/#setup', 'fragment')

expectURL(defaultServerURL('http://server:8080', '/'), 'http://server:8080')
expectURL(defaultServerURL('http://server:8080/', '/constellarr/'), 'http://server:8080/constellarr')
expectURL(defaultServerURL('https://media.example.com', ''), 'https://media.example.com')

if (!isLoopbackServerURL('http://localhost:8080')) throw new Error('localhost must be reported as loopback')
if (!isLoopbackServerURL('http://127.0.0.1')) throw new Error('127.0.0.1 must be reported as loopback')
if (!isLoopbackServerURL('http://[::1]:8080')) throw new Error('::1 must be reported as loopback')
if (isLoopbackServerURL('http://192.168.1.10:8080')) throw new Error('a LAN address is not loopback')
if (isLoopbackServerURL('http://localhost.example.com')) throw new Error('a host that starts with localhost is not loopback')
if (isLoopbackServerURL('not a url')) throw new Error('an unparsable address is not loopback')

expectEqual(
  pairingLink('https://media.example.com/constellarr', 'ABC234'),
  'constellarr://connect?server=https%3A%2F%2Fmedia.example.com%2Fconstellarr&code=ABC234',
  'the pairing link carries the encoded address and the code',
)

expectEqual(expiryLabel(null), 'Never expires', 'a token without expiry never expires')
expectEqual(
  expiryLabel(new Date(Date.UTC(2026, 0, 31)).toISOString(), Date.UTC(2026, 0, 1)),
  'Expires in 30 days',
  'remaining whole days are counted up',
)
expectEqual(expiryLabel(new Date(Date.UTC(2026, 0, 1)).toISOString(), Date.UTC(2026, 0, 2)), 'Expired', 'a past expiry is expired')
expectEqual(expiryLabel('not a date'), 'No expiry date', 'an unreadable expiry is reported plainly')

expectRejected('http://host:0', 'port')
expectRejected('http://host/base/../other', 'base path')
expectRejected('http://host/base/%2e%2e', 'base path')
expectRejected('http://host/a%2fb', 'base path')
expectRejected('http://ho st/app', 'spaces')
expectRejected('http://host/a\tb', 'control')
expectRejected('http://host/a\\b', 'backslash')
expectRejected('http://host/a//b', 'base path')
expectRejected('http://host/a%5Cb', 'base path')
expectRejected('http://host/a%00b', 'base path')
expectRejected('http://host/caf%ff', 'base path')
expectRejected('http://host/100%', 'base path')
expectRejected('http:/host/app', 'full address')

// Base paths follow the phone app's RFC 3986 rule, so every address shown here can be paired.
expectURL('http://host/Media%20Archive', 'http://host/Media%20Archive')
expectURL('http://host/Media Archive/', 'http://host/Media%20Archive')
expectURL('http://host/%7euser/%41pp', 'http://host/~user/App')
expectURL('http://host/caf%c3%a9', 'http://host/caf%C3%A9')
expectURL('http://host/café', 'http://host/caf%C3%A9')
expectURL("http://host/a:b@c!$&'()*+,;=", "http://host/a:b@c!$&'()*+,;=")
expectURL('http://host/a[b]"c', 'http://host/a%5Bb%5D%22c')
expectURL('http://host/a%25b', 'http://host/a%25b')
expectEqual(
  pairingLink('http://host/Media%20Archive', 'ABC234'),
  'constellarr://connect?server=http%3A%2F%2Fhost%2FMedia%2520Archive&code=ABC234',
  'an encoded base path survives the pairing link',
)
expectRejected('http://@host', 'user name')
expectRejected('http://host/?', 'query')
