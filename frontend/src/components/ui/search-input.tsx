import * as React from "react"
import { SearchIcon, XIcon } from "lucide-react"
import { cn } from "cn"
import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/feedback"
import { Input } from "@/components/ui/input"

// Search field with a leading icon. Escape or the clear button empties it; busy shows a spinner in the clear button's place.
function SearchInput({
  value,
  onValueChange,
  busy = false,
  size = "default",
  className,
  onKeyDown,
  ...props
}: Omit<React.ComponentProps<"input">, "value" | "onChange" | "size" | "type"> & {
  value: string
  onValueChange: (value: string) => void
  busy?: boolean
  size?: "default" | "lg"
}) {
  return (
    <div className={cn("relative", className)}>
      <SearchIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-faint-foreground" />
      <Input
        {...props}
        type="search"
        value={value}
        onChange={(event) => onValueChange(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === "Escape" && value) onValueChange("")
          onKeyDown?.(event)
        }}
        className={cn("px-9 pointer-coarse:h-11 [&::-webkit-search-cancel-button]:hidden", size === "lg" && "h-11 text-[15px]")}
      />
      {busy ? (
        <Spinner className="absolute top-1/2 right-3 -translate-y-1/2" />
      ) : (
        value && (
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label="Clear search"
            className="absolute top-1/2 right-1.5 -translate-y-1/2 pointer-coarse:right-1 pointer-coarse:size-9"
            onClick={(event) => {
              onValueChange("")
              event.currentTarget.parentElement?.querySelector("input")?.focus()
            }}
          >
            <XIcon />
          </Button>
        )
      )}
    </div>
  )
}

export { SearchInput }
