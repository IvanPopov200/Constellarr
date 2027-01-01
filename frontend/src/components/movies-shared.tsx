import type { ComponentProps } from 'react'
import { XIcon } from 'lucide-react'
import { cn } from 'cn'
import { CheckboxInput } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { Poster } from '@/components/ui/poster'
import { Select } from '@/components/ui/select'
import { titleOf, torrentCopyNote, useMoviesRouteActive } from '@/components/movies-model'
import type { Movie, MovieProfile, RootFolder } from '@/lib/movies-api'

// Radix portals escape the hidden route wrapper, so dialogs open only on the movies route.
export function MovieDialog({ open = true, ...props }: Omit<ComponentProps<typeof DialogShell>, 'open'> & { open?: boolean }) {
  const routeActive = useMoviesRouteActive()
  return <DialogShell {...props} open={routeActive && open} />
}

// Profile and root folder pickers; an empty value means the server default.
export function ProfileSelect({ value, profiles, onChange, empty = 'Default profile', className, ...props }: { value: string; profiles: Pick<MovieProfile, 'id' | 'name'>[]; onChange: (value: string) => void; empty?: string } & Pick<ComponentProps<'select'>, 'id' | 'aria-label' | 'className'>) {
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
  return <Poster src={src} title={title} kind="movie" width={36} className={cn('aspect-[2/3] w-9 shrink-0 rounded-[5px] ring-1 ring-foreground/[0.06]', className)} />
}

// The choice inside a remove dialog to erase the title's files too.
export function DeleteFilesOption({ checked, onChange }: { checked: boolean; onChange: (checked: boolean) => void }) {
  return (
    <>
      <label className="mt-4 flex cursor-pointer items-center gap-2.5 text-foreground">
        <CheckboxInput checked={checked} onChange={(event) => onChange(event.target.checked)} />
        Also delete its files from disk
      </label>
      <span role="status" className={checked ? 'mt-2 block text-destructive' : 'mt-2 block'}>
        {checked ? `The files are permanently deleted. This cannot be undone. ${torrentCopyNote}` : 'Files on disk are left alone.'}
      </span>
    </>
  )
}

// One active filter, removed with a tap; movies and TV show what is filtered even while the filter panel is closed.
export function FilterChip({ label, onRemove }: { label: string; onRemove: () => void }) {
  return (
    <button
      type="button"
      onClick={onRemove}
      aria-label={`Remove filter ${label}`}
      className="inline-flex h-7 items-center gap-1 rounded-full bg-foreground/[0.07] pr-2 pl-3 text-foreground/90 transition-colors outline-none hover:bg-foreground/[0.12] focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:h-9"
    >
      {label}
      <XIcon aria-hidden="true" className="size-3.5 text-muted-foreground" />
    </button>
  )
}
