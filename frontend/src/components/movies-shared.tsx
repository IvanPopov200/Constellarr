import { useEffect, useRef, useState } from 'react'
import type { ComponentProps } from 'react'
import { cn } from 'cn'
import { DialogShell } from '@/components/ui/dialog'
import { Poster } from '@/components/ui/poster'
import { Select } from '@/components/ui/select'
import { titleOf, useMoviesRouteActive } from '@/components/movies-model'
import type { Movie, MovieProfile, RootFolder } from '@/lib/movies-api'

// Radix portals escape the hidden route wrapper, so dialogs open only on the movies route.
// These dialogs open from state rather than a Radix trigger, so focus returns to whatever opened them.
export function MovieDialog({ open = true, ...props }: Omit<ComponentProps<typeof DialogShell>, 'open'> & { open?: boolean }) {
  const routeActive = useMoviesRouteActive()
  const [opener] = useState(() => document.activeElement as HTMLElement | null)
  const active = useRef(false)
  useEffect(() => {
    if (!open) return
    active.current = true
    return () => {
      active.current = false
      window.setTimeout(() => {
        const focused = document.activeElement
        if (!active.current && (!focused || focused === document.body || focused.closest('[role="dialog"]'))) opener?.focus({ preventScroll: true })
      })
    }
  }, [open, opener])
  return <DialogShell {...props} open={routeActive && open} />
}

// Profile and root folder pickers; an empty value means the server default.
export function ProfileSelect({ value, profiles, onChange, empty = 'Default profile', className, ...props }: { value: string; profiles: MovieProfile[]; onChange: (value: string) => void; empty?: string } & Pick<ComponentProps<'select'>, 'id' | 'aria-label' | 'className'>) {
  return (
    <Select {...props} className={cn('w-full', className)} value={value} onChange={(event) => onChange(event.target.value)}>
      <option value="">{empty}</option>
      {profiles.map((profile) => (
        <option key={profile.id} value={profile.id}>{profile.name}</option>
      ))}
    </Select>
  )
}

export function RootSelect({ value, roots, onChange, empty = 'Default folder', className, ...props }: { value: string; roots: RootFolder[]; onChange: (value: string) => void; empty?: string } & Pick<ComponentProps<'select'>, 'id' | 'aria-label' | 'className'>) {
  return (
    <Select {...props} className={cn('w-full', className)} value={value} onChange={(event) => onChange(event.target.value)}>
      <option value="">{empty}</option>
      {roots.map((root) => (
        <option key={root.id || root.path} value={root.id}>{root.path}</option>
      ))}
    </Select>
  )
}

export function Thumb({ movie, className }: { movie: Movie; className?: string }) {
  return <PosterThumb src={movie.metadata.poster} title={titleOf(movie)} className={className} />
}

export function PosterThumb({ src, title, className }: { src?: string | null; title: string; className?: string }) {
  return <Poster src={src} title={title} kind="movie" className={cn('aspect-[2/3] w-9 shrink-0 rounded-[5px] ring-1 ring-foreground/[0.06]', className)} />
}
