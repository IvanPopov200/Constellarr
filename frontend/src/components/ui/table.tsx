import * as React from "react"
import { cn } from "cn"

// Hairline index table for queues, files, releases, and history. Wrap wide tables so they scroll on phones.
function Table({ className, ...props }: React.ComponentProps<"table">) {
  return (
    <div className="-mx-4 overflow-x-auto px-4 sm:mx-0 sm:px-0">
      <table className={cn("w-full border-collapse text-left text-[13.5px]", className)} {...props} />
    </div>
  )
}

function TableHead({ className, ...props }: React.ComponentProps<"thead">) {
  return <thead className={cn("[&_th]:border-b [&_th]:border-border-strong", className)} {...props} />
}

function TableRow({ className, ...props }: React.ComponentProps<"tr">) {
  return <tr className={cn("border-b border-border transition-colors last:border-b-0 hover:bg-foreground/[0.025]", className)} {...props} />
}

function TableHeader({ className, ...props }: React.ComponentProps<"th">) {
  return <th className={cn("h-9 px-3 text-xs font-medium whitespace-nowrap text-muted-foreground first:pl-0 last:pr-0", className)} {...props} />
}

function TableCell({ className, ...props }: React.ComponentProps<"td">) {
  return <td className={cn("px-3 py-2.5 align-middle first:pl-0 last:pr-0", className)} {...props} />
}

export { Table, TableHead, TableRow, TableHeader, TableCell }
