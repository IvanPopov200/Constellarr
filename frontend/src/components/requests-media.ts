import { FilmIcon, MusicIcon, TvIcon } from 'lucide-react'
import { itemLink } from '@/lib/navigation'
import type { MediaType } from '@/lib/discovery-api'

export const mediaStyles = {
  movie: { icon: FilmIcon, dot: 'bg-hue-movies', text: 'text-hue-movies', chip: 'border-hue-movies/40 bg-hue-movies/10 text-hue-movies' },
  tv: { icon: TvIcon, dot: 'bg-hue-tv', text: 'text-hue-tv', chip: 'border-hue-tv/40 bg-hue-tv/10 text-hue-tv' },
  music: { icon: MusicIcon, dot: 'bg-hue-music', text: 'text-hue-music', chip: 'border-hue-music/40 bg-hue-music/10 text-hue-music' },
} satisfies Record<MediaType, unknown>

export const posterAspect = (type: MediaType) => (type === 'music' ? 'aspect-square' : 'aspect-[2/3]')

// Movies and series open on their detail sheet; music has no artist id here, so it opens the page.
export function libraryHref(mediaType: MediaType, libraryId: string) {
  if (!libraryId) return ''
  if (mediaType === 'movie') return itemLink('movies', libraryId)
  return mediaType === 'tv' ? itemLink('tv-shows', libraryId) : '#music'
}

// IMDb ids and MusicBrainz release groups link to their public pages.
export function providerLink(mediaType: MediaType, providerId: string) {
  if (/^tt\d+$/.test(providerId)) return { href: `https://www.imdb.com/title/${providerId}/`, label: 'IMDb' }
  if (mediaType === 'music' && /^[0-9a-f-]{36}$/.test(providerId)) return { href: `https://musicbrainz.org/release-group/${providerId}`, label: 'MusicBrainz' }
  return null
}
