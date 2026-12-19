import { moveInQueue, withPositions } from './queue-order.ts'

const queue = ['a', 'b', 'c', 'd', 'e']
for (const [picked, to, expected] of [
  [['c'], 'top', 'cabde'],
  [['b', 'd'], 'top', 'bdace'],
  [['b', 'd'], 'bottom', 'acebd'],
  [['c'], 'up', 'acbde'],
  [['c'], 'down', 'abdce'],
  [['b', 'c'], 'up', 'bcade'],
  [['b', 'c'], 'down', 'adbce'],
  [['b', 'd'], 'up', 'badce'],
  [['a', 'b'], 'up', 'abcde'],
  [['a', 'c'], 'up', 'acbde'],
  [['d', 'e'], 'down', 'abcde'],
  [[], 'top', 'abcde'],
] as const) {
  const moved = moveInQueue(queue, new Set(picked), to).join('')
  if (moved !== expected) throw new Error(`moving ${picked.join('')} ${to} gave ${moved}, want ${expected}`)
}

const placed = withPositions([{ id: 'a' }, { id: 'b', queuePosition: 4 }, { id: 'c' }], ['c', 'b'])
if (JSON.stringify(placed.map((row) => row.queuePosition ?? null)) !== '[null,1,0]') throw new Error(`positions = ${JSON.stringify(placed)}`)
