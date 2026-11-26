import * as React from "react"
import { cn } from "cn"

// One block of a settings document: the title and a short note on the left, the controls on the right, hairline above.
function SettingsSection({
  title,
  description,
  aside,
  className,
  children,
}: {
  title: React.ReactNode
  description?: React.ReactNode
  aside?: React.ReactNode
  className?: string
  children: React.ReactNode
}) {
  return (
    <section className={cn("grid gap-x-10 gap-y-4 border-t border-border py-7 first:border-t-0 first:pt-2 lg:grid-cols-[minmax(0,15rem)_minmax(0,1fr)]", className)}>
      <div className="min-w-0">
        <div className="flex items-center justify-between gap-3 lg:block">
          <h2 className="text-[14px] font-semibold">{title}</h2>
          {aside && <div className="lg:mt-2">{aside}</div>}
        </div>
        {description && <p className="mt-1 text-[13px] leading-relaxed text-muted-foreground">{description}</p>}
      </div>
      <div className="min-w-0 space-y-5">{children}</div>
    </section>
  )
}

export { SettingsSection }
