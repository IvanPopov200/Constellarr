import * as React from "react"
import { Dialog } from "radix-ui"
import { CheckIcon, StarIcon, XIcon } from "lucide-react"
import { cn } from "cn"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { CheckboxInput } from "@/components/ui/checkbox"
import { Poster, thumbnailSrc } from "@/components/ui/poster"
import { ProgressBar } from "@/components/ui/progress"
import type { Status, Tone } from "@/components/ui/status"

type Kind = "movie" | "tv" | "music"

// Posters badge the states that need attention, plus neutral states that opt in.
const posterBadges: Partial<Record<Tone, "warning" | "info" | "destructive">> = { signal: "warning", info: "info", destructive: "destructive" }

// Poster-first library tile shared by Movies, TV, and Music grids.
function PosterCard({
  title,
  poster,
  kind,
  meta,
  badge,
  status,
  owned = false,
  footer,
  progress,
  onOpen,
  selectable = false,
  selected = false,
  selectionActive = false,
  onSelectedChange,
  square = false,
  className,
}: {
  title: string
  poster?: string | null
  kind: Kind
  meta?: React.ReactNode
  badge?: React.ReactNode
  // Library state: attention states draw a badge and owned titles a check mark.
  status?: Status
  owned?: boolean
  footer?: React.ReactNode
  progress?: { value: number | null; label: string }
  onOpen: () => void
  selectable?: boolean
  selected?: boolean
  selectionActive?: boolean
  onSelectedChange?: (selected: boolean) => void
  square?: boolean
  className?: string
}) {
  const variant = status && (posterBadges[status.tone] ?? (status.badge ? "neutral" : undefined))
  if (!badge && status && variant) {
    badge = <Badge variant={variant}>{status.label}</Badge>
  }
  return (
    <article className={cn("group/poster relative min-w-0", className)}>
      <div
        className={cn(
          "@container relative overflow-hidden rounded-lg bg-muted ring-1 ring-foreground/[0.06] transition-[transform,box-shadow] duration-200 ease-out group-hover/poster:scale-[1.025] group-hover/poster:shadow-[0_18px_40px_-18px_rgb(0_0_0/90%)] group-active/poster:scale-[0.99] group-focus-within/poster:ring-2 group-focus-within/poster:ring-ring motion-reduce:transform-none",
          selected && "ring-2! ring-foreground!",
          square ? "aspect-square" : "aspect-[2/3]",
        )}
      >
        <Poster src={poster} title={title} kind={kind} width={192} className="absolute inset-0" />
        <button
          type="button"
          onClick={onOpen}
          className="absolute inset-0 z-10 cursor-pointer outline-none"
          aria-label={`Open ${title}`}
        />
        {badge && (
          <div className="pointer-events-none absolute inset-x-2 top-2 z-20 flex flex-col items-end gap-1 @max-[8.5rem]:inset-x-1.5 @max-[8.5rem]:top-1.5 [&_[data-slot=badge]]:max-w-full [&_[data-slot=badge]]:bg-black/75 [&_[data-slot=badge]]:backdrop-blur-sm @max-[8.5rem]:[&_[data-slot=badge]]:px-1 @max-[8.5rem]:[&_[data-slot=badge]]:text-[10px]">
            {badge}
          </div>
        )}
        {selectable && (
          <div
            className={cn(
              // Narrow tiles move the checkbox to the bottom corner so it never covers the status badge.
              "absolute top-2 left-2 z-20 grid size-7 place-items-center rounded-[4px] bg-black/70 transition-opacity duration-150 @max-[8.5rem]:top-auto @max-[8.5rem]:right-1.5 @max-[8.5rem]:bottom-1.5 @max-[8.5rem]:left-auto",
              selected || selectionActive ? "opacity-100" : "opacity-0 group-hover/poster:opacity-100 group-focus-within/poster:opacity-100 max-lg:opacity-100",
            )}
          >
            <CheckboxInput
              checked={selected}
              onChange={(event) => onSelectedChange?.(event.target.checked)}
              aria-label={`Select ${title}`}
            />
          </div>
        )}
        {owned && (
          <span role="img" aria-label="In library" className={cn("absolute right-2 z-20 grid size-6 place-items-center rounded-full bg-success text-background shadow-sm", progress ? "bottom-6" : "bottom-2")}>
            <CheckIcon aria-hidden="true" className="size-3.5" strokeWidth={3} />
          </span>
        )}
        {progress && (
          <div className={cn("absolute inset-x-0 bottom-0 z-20 bg-black/70 px-2 py-1.5", selectable && "@max-[8.5rem]:right-9")}>
            <ProgressBar value={progress.value} label={progress.label} size="sm" />
          </div>
        )}
      </div>
      <div className="mt-2 min-w-0">
        <h3 className="truncate text-[13.5px] leading-snug font-medium" title={title}>{title}</h3>
        {meta && <div className="mt-0.5 flex min-w-0 items-center gap-1.5 truncate text-xs text-muted-foreground">{meta}</div>}
        {footer && <div className="mt-1.5">{footer}</div>}
      </div>
    </article>
  )
}

function PosterGrid({ className, children, dense = false }: { className?: string; children: React.ReactNode; dense?: boolean }) {
  return (
    <div
      className={cn(
        "grid gap-x-3 gap-y-6 sm:gap-x-4 sm:gap-y-7",
        dense ? "grid-cols-[repeat(auto-fill,minmax(96px,1fr))] sm:grid-cols-[repeat(auto-fill,minmax(132px,1fr))]" : "grid-cols-[repeat(auto-fill,minmax(140px,1fr))] sm:grid-cols-[repeat(auto-fill,minmax(180px,1fr))]",
        className,
      )}
    >
      {children}
    </div>
  )
}

function Rating({ value }: { value: number | null | undefined }) {
  if (value === null || value === undefined || !Number.isFinite(value) || value <= 0) return null
  return (
    <span className="inline-flex items-center gap-0.5 tabular-nums">
      <StarIcon aria-hidden="true" className="size-3 fill-current text-faint-foreground" />
      {value.toFixed(1)}
      <span className="sr-only"> rating</span>
    </span>
  )
}

// Hero header for a detail sheet: blurred artwork backdrop, poster, title, facts, and primary actions.
function MediaHero({
  title,
  poster,
  kind,
  eyebrow,
  meta,
  badges,
  actions,
  children,
  square = false,
}: {
  title: string
  poster?: string | null
  kind: Kind
  eyebrow?: React.ReactNode
  meta?: React.ReactNode
  badges?: React.ReactNode
  actions?: React.ReactNode
  children?: React.ReactNode
  square?: boolean
}) {
  return (
    <header className="relative isolate shrink-0 overflow-hidden border-b border-border">
      {poster && (
        <div aria-hidden="true" className="absolute inset-0 -z-10">
          <img src={thumbnailSrc(poster, 48) ?? undefined} alt="" className="size-full scale-110 object-cover object-[50%_25%] opacity-40 blur-3xl" />
          <div className="absolute inset-0 bg-popover/80" />
        </div>
      )}
      <Dialog.Close asChild>
        <Button variant="ghost" size="icon-sm" aria-label="Close" className="absolute top-3 right-3 z-10 bg-black/40 text-foreground hover:bg-black/60">
          <XIcon />
        </Button>
      </Dialog.Close>
      <div className="flex gap-4 px-5 pt-5 pb-5 sm:gap-6 sm:px-6 sm:pt-6">
        <Poster
          src={poster}
          title={title}
          kind={kind}
          eager
          width={160}
          className={cn("w-24 shrink-0 self-start rounded-lg shadow-[0_20px_50px_-15px_rgb(0_0_0/90%)] ring-1 ring-foreground/10 sm:w-40", square ? "aspect-square" : "aspect-[2/3]")}
        />
        <div className="flex min-w-0 flex-1 flex-col pr-8">
          {eyebrow && <p className="eyebrow mb-1">{eyebrow}</p>}
          <Dialog.Title className="font-display text-[26px] leading-tight sm:text-[34px]">{title}</Dialog.Title>
          {meta && <div className="mt-2 flex flex-wrap items-center gap-x-2.5 gap-y-1 text-[13px] text-muted-foreground [&>*+*]:before:mr-2.5 [&>*+*]:before:text-faint-foreground [&>*+*]:before:content-['·']">{meta}</div>}
          {badges && <div className="mt-3 flex flex-wrap items-center gap-1.5">{badges}</div>}
          {children && <Dialog.Description asChild><div className="mt-3 line-clamp-3 max-w-2xl text-[13px] leading-relaxed text-foreground/75">{children}</div></Dialog.Description>}
          {!children && <Dialog.Description className="sr-only">{title}</Dialog.Description>}
          {actions && <div className="mt-auto flex flex-wrap items-center gap-2 pt-4">{actions}</div>}
        </div>
      </div>
    </header>
  )
}

export { PosterCard, PosterGrid, MediaHero, Rating }
