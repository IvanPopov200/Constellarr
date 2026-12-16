import { ArrowUpRight } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useLoad } from '@/components/movies-model'
import { moviesApi } from '@/lib/movies-api'
import { tvApi } from '@/lib/tv-api'

// Renders nothing until Jellyfin confirms it has the title, so a missing or unreachable server never shows a dead link.
export function OpenInJellyfin({ kind, id, size }: { kind: 'movie' | 'tv'; id: string; size?: 'xs' | 'sm' | 'default' }) {
  const { data } = useLoad((signal) => (kind === 'movie' ? moviesApi : tvApi).jellyfinLink(id, signal), `${kind}:${id}`)
  if (!data?.url) return null
  return (
    <Button asChild size={size} variant="outline">
      <a href={data.url} target="_blank" rel="noreferrer">
        Open in Jellyfin
        <ArrowUpRight data-icon="inline-end" />
      </a>
    </Button>
  )
}
