import { cn } from 'cn'

// TMDB's API terms require this notice and a logo less prominent than Constellarr's own.
export function TMDBAttribution({ className }: { className?: string }) {
  return (
    <div className={cn('flex flex-col items-start gap-2 text-xs text-muted-foreground sm:flex-row sm:items-center sm:gap-3', className)}>
      <a href="https://www.themoviedb.org/" target="_blank" rel="noreferrer" className="shrink-0 rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring">
        <img src="/tmdb.svg" alt="TMDB" width={91} height={12} className="h-3 w-auto" />
      </a>
      <p>This product uses the TMDB API but is not endorsed or certified by TMDB.</p>
    </div>
  )
}
