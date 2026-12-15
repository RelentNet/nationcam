import {
  ArrowDownAZ,
  ArrowUpAZ,
  CalendarArrowDown,
  CalendarArrowUp,
  Search,
  X,
} from 'lucide-react'
import { useRef } from 'react'
import { controlClasses } from '@/components/ui/Field'

export type SortOption = 'a-z' | 'z-a' | 'newest' | 'oldest'

interface CameraToolbarProps {
  /** Current search query (controlled) */
  search: string
  /** Called when search changes */
  onSearchChange: (value: string) => void
  /** Current sort (controlled) */
  sort: SortOption
  /** Called when sort changes */
  onSortChange: (value: SortOption) => void
  /** Total number of results after filtering */
  resultCount: number
  /** Label for what's being shown (e.g. "cameras", "streams") */
  label?: string
}

const SORT_OPTIONS: Array<{
  value: SortOption
  label: string
  icon: typeof ArrowDownAZ
}> = [
  { value: 'a-z', label: 'A → Z', icon: ArrowDownAZ },
  { value: 'z-a', label: 'Z → A', icon: ArrowUpAZ },
  { value: 'newest', label: 'Newest', icon: CalendarArrowDown },
  { value: 'oldest', label: 'Oldest', icon: CalendarArrowUp },
]

/** The instant search box: filters as you type, with a clear button. */
export function SearchInput({
  value,
  onChange,
  placeholder,
  className = '',
}: {
  value: string
  onChange: (value: string) => void
  /** Also the field's accessible name. */
  placeholder: string
  className?: string
}) {
  const inputRef = useRef<HTMLInputElement>(null)
  return (
    <div className={`relative ${className}`}>
      <Search
        size={16}
        aria-hidden="true"
        className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-subtext0"
      />
      <input
        ref={inputRef}
        type="search"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        aria-label={placeholder}
        className={`${controlClasses} h-10 pr-10 pl-9 [&::-webkit-search-cancel-button]:hidden`}
      />
      {value && (
        <button
          type="button"
          onClick={() => {
            onChange('')
            inputRef.current?.focus()
          }}
          className="absolute top-1/2 right-1.5 flex h-7 w-7 -translate-y-1/2 items-center justify-center rounded-[2px] text-subtext0 transition-colors hover:bg-surface1 hover:text-text"
          aria-label="Clear search"
        >
          <X size={16} aria-hidden="true" />
        </button>
      )}
    </div>
  )
}

export default function CameraToolbar({
  search,
  onSearchChange,
  sort,
  onSortChange,
  resultCount,
  label = 'cameras',
}: CameraToolbarProps) {
  return (
    <div className="mb-4 flex flex-col gap-3 sm:flex-row sm:items-center">
      <SearchInput
        value={search}
        onChange={onSearchChange}
        placeholder={`Search ${label}`}
        className="flex-1"
      />

      <div
        role="group"
        aria-label="Sort"
        className="flex h-10 items-center gap-1 rounded-[2px] border border-border-strong bg-surface0 p-1"
      >
        {SORT_OPTIONS.map((opt) => {
          const Icon = opt.icon
          const isActive = sort === opt.value
          return (
            <button
              key={opt.value}
              type="button"
              onClick={() => onSortChange(opt.value)}
              aria-pressed={isActive}
              className={`inline-flex h-full flex-1 items-center justify-center gap-1.5 rounded-[2px] px-3 text-sm font-medium whitespace-nowrap transition-colors duration-150 ${
                isActive
                  ? 'bg-surface2 text-text'
                  : 'text-subtext1 hover:bg-surface1 hover:text-text'
              }`}
              aria-label={`Sort ${opt.label}`}
              title={`Sort ${opt.label}`}
            >
              <Icon size={16} aria-hidden="true" />
              <span className="hidden sm:inline">{opt.label}</span>
            </button>
          )
        })}
      </div>

      {/* Fixed width, so the row never shifts as the count changes. */}
      <span className="num shrink-0 text-sm text-subtext1 sm:w-24 sm:text-right">
        {resultCount} {resultCount === 1 ? label.replace(/s$/, '') : label}
      </span>
    </div>
  )
}
