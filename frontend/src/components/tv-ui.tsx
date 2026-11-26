import type { ReactNode } from 'react'
import { DropdownMenu } from 'radix-ui'
import { EllipsisIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'

const menuItemClass =
  'flex h-9 cursor-pointer items-center gap-2.5 rounded-md px-2.5 text-[13.5px] outline-none select-none data-[disabled]:pointer-events-none data-[disabled]:opacity-40 data-[highlighted]:bg-foreground/[0.08] [&_svg]:size-4 [&_svg]:text-muted-foreground pointer-coarse:h-11'

// Overflow menu for secondary row actions; children are RowMenuItem elements.
export function RowMenu({ label, children }: { label: string; children: ReactNode }) {
  return (
    <DropdownMenu.Root modal={false}>
      <DropdownMenu.Trigger asChild>
        <Button variant="ghost" size="icon-sm" aria-label={label} title={label}>
          <EllipsisIcon />
        </Button>
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content
          align="end"
          sideOffset={4}
          className="z-[60] min-w-44 rounded-xl border border-border bg-popover p-1 text-popover-foreground shadow-overlay data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:zoom-in-[0.97] motion-reduce:animate-none"
        >
          {children}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  )
}

export function RowMenuItem({ onSelect, href, download, children }: { onSelect?: () => void; href?: string; download?: boolean; children: ReactNode }) {
  return (
    <DropdownMenu.Item className={menuItemClass} onSelect={onSelect} asChild={Boolean(href)}>
      {href ? <a href={href} download={download}>{children}</a> : children}
    </DropdownMenu.Item>
  )
}
