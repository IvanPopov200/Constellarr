// Pure rules behind Home's setup checklist, kept apart so they run under node --test.

type Library = { movies: { files: unknown[] | null }[]; series: { downloaded: number }[]; artists: { status: string }[] }

// The checklist stays until something downloads: any queued or past job, or a library file, ends it.
export function downloadStarted({ movies, series, artists }: Library, jobs: unknown[]) {
  return jobs.length > 0 || movies.some((movie) => (movie.files?.length ?? 0) > 0) || series.some((show) => show.downloaded > 0) || artists.some((artist) => artist.status !== 'wanted' && artist.status !== 'unmonitored')
}

// Every install starts with a movie folder inside its own data folder, so only a different folder counts as chosen.
// An unknown data folder proves nothing, so the step stays open.
export function storageChosen(roots: string[], directory?: string) {
  if (directory === undefined) return false
  const builtIn = `${directory.replace(/\/+$/, '')}/library/movies`
  return roots.some((root) => root !== builtIn)
}
