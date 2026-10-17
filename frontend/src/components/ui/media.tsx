import * as React from "react"
import { Dialog } from "radix-ui"
import { StarIcon, XIcon } from "lucide-react"
import { cn } from "cn"
import { Button } from "@/components/ui/button"
import { CheckboxInput } from "@/components/ui/checkbox"
import { Poster } from "@/components/ui/poster"
import { ProgressBar } from "@/components/ui/progress"

type Kind = "movie" | "tv" | "music"

// Poster-first library tile shared by Movies, TV, and Music grids.
function PosterCard({
  title,
  poster,
  kind,
  meta,
  badge,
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
  return (
    <article className={cn("group/poster relative min-w-0", className)}>
      <div
        className={cn(
          "@container relative overflow-hidden rounded-xl bg-muted shadow-[0_1px_2px_rgb(0_0_0/50%),0_12px_28px_-14px_rgb(0_0_0/90%)] ring-1 ring-white/[0.07] transition-[transform,box-shadow] duration-300 ease-[var(--ease-out-quint)] group-hover/poster:-translate-y-1 group-hover/poster:shadow-[0_1px_2px_rgb(0_0_0/50%),0_22px_40px_-16px_rgb(0_0_0/95%),0_0_0_1px_color-mix(in_oklab,var(--section)_45%,transparent)] group-focus-within/poster:shadow-[0_0_0_2px_var(--ring)]",
          selected && "shadow-[0_0_0_2px_var(--primary)]!",
          square ? "aspect-square" : "aspect-[2/3]",
        )}
      >
        <Poster src={poster} title={title} kind={kind} className="absolute inset-0 transition-transform duration-500 ease-[var(--ease-out-quint)] group-hover/poster:scale-[1.03]" />
        <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 bottom-0 h-1/3 bg-gradient-to-t from-black/70 to-transparent opacity-0 transition-opacity duration-300 group-hover/poster:opacity-100" />
        <button
          type="button"
          onClick={onOpen}
          className="absolute inset-0 z-10 cursor-pointer outline-none"
          aria-label={`Open ${title}`}
        />
        {badge && (
          <div className="pointer-events-none absolute inset-x-2 top-2 z-20 flex flex-col items-end gap-1 @max-[8.5rem]:inset-x-1.5 @max-[8.5rem]:top-1.5 [&_[data-slot=badge]]:max-w-full [&_[data-slot=badge]]:shadow-[0_2px_8px_rgb(0_0_0/50%)] [&_[data-slot=badge]]:backdrop-blur-md @max-[8.5rem]:[&_[data-slot=badge]]:px-1 @max-[8.5rem]:[&_[data-slot=badge]]:text-[10px]">
            {badge}
          </div>
        )}
        {selectable && (
          <div
            className={cn(
              // Narrow tiles move the checkbox to the bottom corner so it never covers the status badge.
              "absolute top-2 left-2 z-20 grid size-7 place-items-center rounded-lg bg-black/55 backdrop-blur-md transition-opacity duration-150 @max-[8.5rem]:top-auto @max-[8.5rem]:right-1.5 @max-[8.5rem]:bottom-1.5 @max-[8.5rem]:left-auto",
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
        {progress && (
          <div className={cn("absolute inset-x-2 bottom-2 z-20 rounded-full bg-black/50 p-[3px] backdrop-blur-md", selectable && "@max-[8.5rem]:right-10")}>
            <ProgressBar value={progress.value} label={progress.label} size="sm" />
          </div>
        )}
      </div>
      <div className="mt-2.5 min-w-0 px-0.5">
        <h3 className="truncate text-[13.5px] leading-snug font-semibold" title={title}>{title}</h3>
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
        "grid gap-x-3 gap-y-6 sm:gap-x-5 sm:gap-y-8",
        dense ? "grid-cols-[repeat(auto-fill,minmax(96px,1fr))] sm:grid-cols-[repeat(auto-fill,minmax(132px,1fr))]" : "grid-cols-[repeat(auto-fill,minmax(100px,1fr))] sm:grid-cols-[repeat(auto-fill,minmax(160px,1fr))]",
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
      <StarIcon aria-hidden="true" className="size-3 fill-hue-movies text-hue-movies" />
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
          <img src={poster} alt="" className="size-full scale-125 object-cover opacity-35 blur-3xl saturate-150" />
          <div className="absolute inset-0 bg-gradient-to-b from-popover/40 via-popover/80 to-popover" />
        </div>
      )}
      <Dialog.Close asChild>
        <Button variant="ghost" size="icon-sm" aria-label="Close" className="absolute top-3 right-3 z-10 bg-black/25 backdrop-blur-md hover:bg-black/40">
          <XIcon />
        </Button>
      </Dialog.Close>
      <div className="flex gap-4 px-5 pt-5 pb-5 sm:gap-6 sm:px-6 sm:pt-6">
        <Poster
          src={poster}
          title={title}
          kind={kind}
          eager
          className={cn("w-24 shrink-0 self-start rounded-xl shadow-[0_16px_40px_-12px_rgb(0_0_0/90%)] ring-1 ring-white/10 sm:w-36", square ? "aspect-square" : "aspect-[2/3]")}
        />
        <div className="flex min-w-0 flex-1 flex-col pr-8">
          {eyebrow && <p className="eyebrow mb-1.5 text-section!">{eyebrow}</p>}
          <Dialog.Title className="font-heading text-xl leading-tight font-extrabold tracking-[-0.025em] sm:text-[28px]">{title}</Dialog.Title>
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
