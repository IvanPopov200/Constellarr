import { formatAge, timestamp } from './format.ts'

for (const date of ['', 'bad date', '0001-01-01T00:00:00Z', '0001-01-01T00:00:00.000+00:00']) {
  if (timestamp(date) !== null || formatAge(date) !== 'unknown age') throw new Error('an absent publication date must show unknown age')
}
if (timestamp('1970-01-01T00:00:00Z') !== 0) throw new Error('the Unix epoch is a valid publication date')
if (formatAge(new Date(Date.now() - 3_600_000).toISOString()) !== '1h ago') throw new Error('valid release ages still show elapsed time')
