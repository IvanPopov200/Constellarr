import { cn } from 'cn'
import { Poster } from '@/components/ui/poster'
import { mediaStyles, posterAspect } from '@/components/requests-media'
import { mediaTypeLabel, type MediaType } from '@/lib/discovery-api'

// The media kind as a small hue dot and its name, so mixed lists stay scannable without coloured badges.
export function MediaKind({ type, label = mediaTypeLabel(type), className }: { type: MediaType; label?: string; className?: string }) {
  return (
    <span className={cn('inline-flex min-w-0 items-center gap-1.5', className)}>
      <span aria-hidden="true" className={cn('size-1.5 shrink-0 rounded-full', mediaStyles[type].dot)} />
      <span className="truncate">{label}</span>
    </span>
  )
}

// Small artwork for rows; missing art is a neutral block with the initial rather than a tinted icon tile.
export function Thumb({ src, title, kind, className }: { src: string; title: string; kind: MediaType; className?: string }) {
  const shape = cn('shrink-0', posterAspect(kind), className)
  if (src) return <Poster src={src} title={title} kind={kind} width={64} className={cn('[&_svg]:hidden', shape)} />
  return (
    <span aria-hidden="true" className={cn('grid place-items-center bg-foreground/[0.06] text-[13px] font-semibold text-faint-foreground', shape)}>
      {title.trim()[0]?.toUpperCase()}
    </span>
  )
}
