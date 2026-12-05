import type { ReactNode, Ref } from 'react'
import { CheckIcon, ChevronLeftIcon } from 'lucide-react'
import { BrandMark } from '@/components/brand-mark'
import { Button } from '@/components/ui/button'
import { cn } from 'cn'

export type SetupStop = {
  key: string
  label: string
  state: 'done' | 'current' | 'upcoming'
  onSelect?: () => void
}

// First-run pages share one brand line and one content width; steps add a named rail inside it.
export function SetupFrame({ children }: { children: ReactNode }) {
  return (
    <main id="main-content" className="mx-auto flex min-h-svh w-full max-w-[78rem] flex-col px-5 pt-6 pb-12 sm:px-10 sm:pt-10">
      <div className="mb-8 flex items-center gap-2 border-b border-border pb-5 text-sm font-semibold sm:mb-12">
        <BrandMark className="size-6" />Constellarr
        <span className="ml-auto text-xs font-medium text-muted-foreground">Setup guide</span>
      </div>
      {children}
    </main>
  )
}

export function SetupWorkspace({ rail, children }: { rail: ReactNode; children: ReactNode }) {
  return (
    <div className="grid min-w-0 gap-8 lg:grid-cols-[13rem_minmax(0,1fr)] lg:gap-14">
      {rail}
      <div className="min-w-0">{children}</div>
    </div>
  )
}

export function SetupHeading({ title, description, headingRef }: { title: ReactNode; description?: ReactNode; headingRef?: Ref<HTMLHeadingElement> }) {
  return (
    <header className="min-w-0">
      <h1 ref={headingRef} id="setup-heading" tabIndex={-1} className="font-display text-[28px] leading-tight outline-none sm:text-[34px]">{title}</h1>
      {description && <p className="mt-2 max-w-xl text-[13.5px] leading-relaxed text-muted-foreground">{description}</p>}
    </header>
  )
}

// Orientation for a setup path: named stops on desktop, a counted progress line on phones.
// A compact phone rail loses the tappable stops, so it offers the previous reachable one as a way back.
export function SetupRail({ stops, label = 'Setup steps', heading = 'Steps', note }: { stops: SetupStop[]; label?: string; heading?: string; note?: ReactNode }) {
  const current = Math.max(0, stops.findIndex(stop => stop.state === 'current'))
  const previous = stops.slice(0, current).reverse().find(stop => stop.onSelect)
  return (
    <>
      <div className="lg:hidden">
        <div className="flex items-baseline justify-between gap-3">
          <p className="figures text-xs text-muted-foreground">Step {current + 1} of {stops.length}</p>
          <p className="min-w-0 truncate text-xs text-muted-foreground">{stops[current]?.label}</p>
        </div>
        <ol aria-hidden="true" className="mt-2 flex gap-1">
          {stops.map(stop => <li key={stop.key} className={cn('h-1 flex-1 rounded-full', stop.state === 'upcoming' ? 'bg-muted' : stop.state === 'current' ? 'bg-foreground' : 'bg-foreground/35')} />)}
        </ol>
        {previous?.onSelect && (
          <Button variant="ghost" size="sm" className="mt-2 -ml-3" onClick={previous.onSelect}>
            <ChevronLeftIcon data-icon="inline-start" />Back to {previous.label}
          </Button>
        )}
        {note && <div className="mt-3 text-xs leading-relaxed text-faint-foreground">{note}</div>}
      </div>
      <nav aria-label={label} className="hidden lg:block">
        <div className="sticky top-10">
          <p className="text-[13px] font-semibold">{heading}</p>
          <p className="figures mt-0.5 text-xs text-muted-foreground">Step {current + 1} of {stops.length}</p>
          <ol className="mt-4 divide-y divide-border border-y border-border">
            {stops.map((stop, index) => {
              const mark = stop.state === 'done' ? (
                <span className="grid size-5 shrink-0 place-items-center rounded-full border border-foreground/25 text-foreground"><CheckIcon aria-hidden="true" className="size-3" strokeWidth={3} /></span>
              ) : (
                <span className={cn('figures grid size-5 shrink-0 place-items-center rounded-full border text-[11px] font-semibold', stop.state === 'current' ? 'border-foreground bg-foreground text-background' : 'border-border text-faint-foreground')}>{index + 1}</span>
              )
              const row = <>{mark}<span className="min-w-0 truncate">{stop.label}</span></>
              return (
                <li key={stop.key}>
                  {stop.onSelect && stop.state !== 'current' ? (
                    <button type="button" onClick={stop.onSelect} className="flex min-h-11 w-full items-center gap-3 px-1 text-left text-[13.5px] text-muted-foreground transition-colors outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring">{row}</button>
                  ) : (
                    <div aria-current={stop.state === 'current' ? 'step' : undefined} className={cn('flex min-h-11 items-center gap-3 px-1 text-[13.5px]', stop.state === 'current' ? 'font-semibold text-foreground' : 'text-muted-foreground')}>{row}</div>
                  )}
                </li>
              )
            })}
          </ol>
          {note && <p className="mt-4 text-xs leading-relaxed text-faint-foreground">{note}</p>}
        </div>
      </nav>
    </>
  )
}

// Quiet prerequisite or context note, separated by a hairline rather than another card.
export function SetupContext({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="border-t border-border pt-4">
      <h2 className="text-[13px] font-medium">{title}</h2>
      <p className="mt-1 text-[13px] leading-relaxed text-muted-foreground">{children}</p>
    </div>
  )
}
