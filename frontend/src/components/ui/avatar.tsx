import { cn } from "cn"

// Initials in a circle for people and artists; the letters scale with the circle's width.
function Avatar({ name, className }: { name: string; className?: string }) {
  const initials = name
    .split(/\s+/)
    .filter((word) => /\p{L}|\d/u.test(word[0] ?? ""))
    .slice(0, 2)
    .map((word) => word[0].toUpperCase())
    .join("")
  return (
    <span aria-hidden="true" className={cn("@container grid aspect-square w-9 shrink-0 place-items-center rounded-full bg-foreground/[0.08]", className)}>
      <span className="text-[36cqw] font-semibold text-muted-foreground">{initials || "?"}</span>
    </span>
  )
}

export { Avatar }
