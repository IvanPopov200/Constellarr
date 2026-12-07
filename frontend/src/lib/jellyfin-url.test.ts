import { isPublicCleartextHTTP } from './jellyfin-url.ts'

// Runs with `node --test src/lib/jellyfin-url.test.ts`.

const allowed = [
  '',
  '   ',
  'not-a-url',
  'https://jellyfin.example.com',
  'HTTPS://JELLYFIN.EXAMPLE.COM:8920/jellyfin',
  'https://8.8.8.8:8920',
  'http://127.0.0.1:8096',
  'http://10.0.0.1:8096',
  'http://172.16.0.1:8096',
  'http://172.31.255.254:8096',
  'http://192.168.1.50:8096',
  'http://100.64.0.1:8096',
  'http://100.127.255.254:8096',
  'http://[::1]:8096',
  'http://[fc00::1]:8096',
  'http://[fd12:3456::1]:8096',
  'http://[fe80::1]:8096',
  'http://[febf::1]:8096',
  'http://[fe80::1%25eth0]:8096',
  'http://[::ffff:127.0.0.1]:8096',
  'http://[::ffff:10.0.0.5]:8096',
  'http://[::ffff:172.16.5.4]:8096',
  'http://[::ffff:192.168.1.50]:8096',
  'http://[::ffff:100.64.0.5]:8096',
  'http://[::ffff:c0a8:0132]:8096',
  'http://localhost:8096',
  'http://LOCALHOST.:8096',
  'http://sub.localhost:8096',
  'http://jellyfin.local:8096',
  'http://JELLYFIN.LOCAL.:8096',
  'http://jellyfin.tail1234.ts.net:8096',
  'http://JELLYFIN.TAIL1234.TS.NET.:8096',
  'http://jellyfin:8096',
  'http://media-box:8096',
  'http://jellyfin_server:8096',
]

for (const value of allowed) {
  if (isPublicCleartextHTTP(value)) {
    throw new Error(`expected ${JSON.stringify(value)} not to warn as public cleartext HTTP`)
  }
}

const cleartext = [
  'http://jellyfin.example.com',
  'http://jellyfin.example.com:8096',
  'HTTP://JELLYFIN.EXAMPLE.COM:8096',
  'http://8.8.8.8:8096',
  'http://0.0.0.0:8096',
  'http://169.254.169.254:8096',
  'http://172.15.255.255:8096',
  'http://172.32.0.1:8096',
  'http://100.63.255.255:8096',
  'http://100.128.0.1:8096',
  'http://[2001:db8::1]:8096',
  'http://[::]:8096',
  'http://[fe00::1]:8096',
  'http://[fec0::1]:8096',
  'http://[2001:db8::1%25eth0]:8096',
  'http://[::ffff:8.8.8.8]:8096',
  'http://[::ffff:172.32.0.1]:8096',
  'http://[::ffff:100.128.0.1]:8096',
  'http://localhost.example.com:8096',
  'http://ts.net:8096',
  'http://evilts.net:8096',
  'http://.local:8096',
  'http://jellyfin.:8096',
  'http://127.0.0.1.:8096',
  'http://127.1:8096',
  'http://0177.0.0.1:8096',
  'http://0x7f000001:8096',
  'http://2130706433:8096',
  'http://134744072:8096',
  'http://0x08080808:8096',
  'http://media.example.com/My Media',
]

for (const value of cleartext) {
  if (!isPublicCleartextHTTP(value)) {
    throw new Error(`expected ${JSON.stringify(value)} to warn as public cleartext HTTP`)
  }
}
