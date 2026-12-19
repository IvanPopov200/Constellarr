export type QueueMove = 'top' | 'up' | 'down' | 'bottom'

// The queue's ids after moving the picked ones: to either end in their current order, or one place towards it.
export function moveInQueue(ids: string[], picked: Set<string>, to: QueueMove) {
  if (to === 'top' || to === 'bottom') {
    const chosen = ids.filter((id) => picked.has(id))
    const rest = ids.filter((id) => !picked.has(id))
    return to === 'top' ? [...chosen, ...rest] : [...rest, ...chosen]
  }
  const next = [...ids]
  const step = to === 'up' ? -1 : 1
  // Starting at the end the rows move towards keeps picked neighbours together instead of swapping them.
  for (let index = to === 'up' ? 1 : next.length - 2; index >= 0 && index < next.length; index -= step) {
    if (picked.has(next[index]) && !picked.has(next[index + step])) [next[index], next[index + step]] = [next[index + step], next[index]]
  }
  return next
}

// Rows carrying the place the given order just gave them, so a list re-sorts before the server answers.
export function withPositions<T extends { id: string; queuePosition?: number }>(rows: T[], ids: string[]) {
  return rows.map((row) => (ids.includes(row.id) ? { ...row, queuePosition: ids.indexOf(row.id) } : row))
}
