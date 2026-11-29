import * as React from "react"
import { DropdownMenu } from "radix-ui"
import { cn } from "cn"

// Action menu on a popover surface, opened by the trigger element.
function Menu({
  trigger,
  side,
  align = "end",
  children,
}: {
  trigger: React.ReactElement
  side?: "top" | "bottom"
  align?: "start" | "end"
  children: React.ReactNode
}) {
  return (
    <DropdownMenu.Root modal={false}>
      <DropdownMenu.Trigger asChild>{trigger}</DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content
          side={side}
          align={align}
          sideOffset={6}
          collisionPadding={12}
          className="z-[60] min-w-48 rounded-xl border border-border bg-popover p-1 text-popover-foreground shadow-overlay outline-none duration-150 data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:zoom-in-[0.97] motion-reduce:animate-none"
        >
          {children}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  )
}

function MenuItem({
  onSelect,
  href,
  download,
  disabled,
  destructive,
  children,
}: {
  onSelect?: () => void
  href?: string
  download?: boolean
  disabled?: boolean
  destructive?: boolean
  children: React.ReactNode
}) {
  return (
    <DropdownMenu.Item
      disabled={disabled}
      onSelect={onSelect}
      asChild={Boolean(href)}
      className={cn(
        "flex h-9 cursor-default items-center gap-2.5 rounded-md px-2.5 text-[13.5px] outline-none select-none data-[disabled]:pointer-events-none data-[disabled]:opacity-40 data-[highlighted]:bg-foreground/[0.08] pointer-coarse:h-11 [&_svg]:size-4 [&_svg]:text-muted-foreground",
        destructive && "text-destructive [&_svg]:text-current",
      )}
    >
      {href ? <a href={href} download={download}>{children}</a> : children}
    </DropdownMenu.Item>
  )
}

function MenuLabel({ children }: { children: React.ReactNode }) {
  return <DropdownMenu.Label className="truncate px-2.5 pt-1.5 pb-1 text-xs text-muted-foreground">{children}</DropdownMenu.Label>
}

export { Menu, MenuItem, MenuLabel }
