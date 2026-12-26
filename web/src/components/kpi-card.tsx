import type { ReactNode } from 'react'

import { cn } from '@/lib/utils'

/**
 * A single number with its label above and context below: 12px secondary
 * label, 24px semibold value, 12px note (web/CLAUDE.md).
 */
export function KpiCard({
  label,
  value,
  note,
  tone,
  onClick,
  active,
}: {
  label: string
  value: ReactNode
  note?: ReactNode
  /** A token name such as --state-breach, for values that demand attention. */
  tone?: string
  /** When present, the whole card becomes a toggle that applies a preset filter. */
  onClick?: () => void
  active?: boolean
}) {
  const content = (
    <>
      <div className="text-xs text-muted-foreground">{label}</div>
      <div
        className={cn('tabular mt-1 text-2xl font-semibold')}
        style={tone ? { color: `var(${tone})` } : undefined}
      >
        {value}
      </div>
      {note !== undefined && <div className="mt-1 text-xs text-muted-foreground">{note}</div>}
    </>
  )
  const className = cn(
    'rounded-md border bg-card p-4 text-left',
    onClick && 'cursor-pointer transition-colors hover:border-foreground/30 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/30',
    active && 'border-foreground/60 bg-muted/50',
  )
  if (onClick) {
    return (
      <button type="button" onClick={onClick} aria-pressed={active ?? false} className={cn('block w-full', className)}>
        {content}
      </button>
    )
  }
  return <div className={className}>{content}</div>
}
