import { ChevronDown } from 'lucide-react'
import { useCallback, useId, useRef, useState } from 'react'
import type { KeyboardEvent } from 'react'

import { Input } from '@/components/ui/input'
import { cn } from '@/lib/utils'

type Option = { value: string; label: string }

/**
 * A single choice from a long list: typing narrows it by keyword, and the
 * list shows ten options before it scrolls. An empty value is "all".
 */
export function SearchSelect({
  id,
  value,
  onChange,
  options,
  allLabel,
  emptyLabel,
  searchLabel,
}: {
  id?: string
  value: string
  onChange: (next: string) => void
  options: Option[]
  allLabel: string
  emptyLabel: string
  searchLabel: string
}) {
  const listId = useId()
  const list = useRef<HTMLUListElement>(null)
  const [isOpen, setIsOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [active, setActive] = useState(0)

  const selected = options.find((option) => option.value === value)
  const keyword = query.trim().toLowerCase()
  const shown = keyword
    ? options.filter((option) => option.label.toLowerCase().includes(keyword))
    : [{ value: '', label: allLabel }, ...options]
  const current = Math.min(active, shown.length - 1)

  const reveal = (index: number) => revealRow(list.current, index)
  const attachList = useCallback((node: HTMLUListElement | null) => {
    list.current = node
    if (node) revealRow(node, Array.from(node.children).findIndex((item) => item.getAttribute('aria-selected') === 'true'))
  }, [])

  const open = () => {
    if (isOpen) return
    setQuery('')
    setActive(options.findIndex((option) => option.value === value) + 1)
    setIsOpen(true)
  }
  const close = () => {
    setIsOpen(false)
    setQuery('')
  }
  const choose = (option: Option) => {
    onChange(option.value)
    close()
  }
  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.nativeEvent.isComposing) return
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault()
      if (!isOpen) return open()
      const step = event.key === 'ArrowDown' ? 1 : -1
      const next = Math.max(0, Math.min(shown.length - 1, current + step))
      setActive(next)
      reveal(next)
    } else if (event.key === 'Enter' && isOpen) {
      event.preventDefault()
      if (shown[current]) choose(shown[current])
    } else if (event.key === 'Escape' && isOpen) {
      event.preventDefault()
      close()
    }
  }

  return (
    <div className="relative">
      <Input
        id={id}
        role="combobox"
        aria-expanded={isOpen}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={isOpen && shown[current] ? `${listId}-${current}` : undefined}
        autoComplete="off"
        className="pr-7"
        value={isOpen ? query : (selected?.label ?? allLabel)}
        placeholder={selected?.label ?? searchLabel}
        title={selected?.label}
        onFocus={open}
        onClick={open}
        onBlur={close}
        onKeyDown={onKeyDown}
        onChange={(event) => {
          setIsOpen(true)
          setQuery(event.target.value)
          setActive(0)
        }}
      />
      <ChevronDown className="pointer-events-none absolute right-2 top-2.5 size-3 text-muted-foreground" />
      {isOpen && (
        <ul
          ref={attachList}
          id={listId}
          role="listbox"
          // Ten rows of 32px, plus the padding and border.
          className="absolute left-0 right-0 top-full z-30 mt-1 max-h-[330px] overflow-y-auto rounded-md border bg-popover p-1 text-sm text-foreground shadow-md"
          onMouseDown={(event) => event.preventDefault()}
        >
          {shown.length === 0 && <li className="px-2 py-1.5 text-xs text-muted-foreground">{emptyLabel}</li>}
          {shown.map((option, index) => (
            <li
              key={option.value}
              id={`${listId}-${index}`}
              role="option"
              aria-selected={option.value === value}
              title={option.label}
              className={cn(
                'h-8 cursor-pointer truncate rounded-md px-2 leading-8',
                index === current && 'bg-muted',
                option.value === value && 'font-medium text-primary',
              )}
              onMouseEnter={() => setActive(index)}
              onClick={() => choose(option)}
            >
              {option.label}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

function revealRow(list: HTMLUListElement | null, index: number) {
  const item = list?.children[index]
  if (item && typeof item.scrollIntoView === 'function') item.scrollIntoView({ block: 'nearest' })
}
