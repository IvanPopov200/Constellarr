import type { ReactNode } from 'react'
import { thumbnailSrc } from '@/components/ui/poster'

// A title hero's background: the backdrop, else the blurred poster, then any extra layers such as a trailer, under gradients that keep the text readable.
export function HeroArtwork({ backdrop, poster, children }: { backdrop?: string; poster?: string; children?: ReactNode }) {
  return (
    <>
      {backdrop ? (
        <img src={backdrop} alt="" className="absolute inset-0 -z-10 size-full object-cover object-top" />
      ) : (
        poster && <img src={thumbnailSrc(poster, 48) ?? undefined} alt="" className="absolute inset-0 -z-10 size-full scale-110 object-cover opacity-50 blur-3xl" />
      )}
      {children}
      <div aria-hidden="true" className="absolute inset-0 -z-10 bg-gradient-to-t from-black via-black/30 to-black/20 sm:bg-gradient-to-r sm:from-black/85 sm:via-black/35 sm:to-transparent" />
      <div aria-hidden="true" className="absolute inset-x-0 bottom-0 -z-10 h-1/3 bg-gradient-to-t from-black/80 to-transparent" />
    </>
  )
}
