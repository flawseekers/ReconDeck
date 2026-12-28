import { ArrowDown, ArrowUp, ChevronsUpDown, Trash2 } from 'lucide-react'

const ROW_LIMITS = [100, 500, 1000] // rowLimits in the backend
export const DEFAULT_ROW_LIMIT = ROW_LIMITS[0]
const MAX_ANIMATED_ROWS = 100 // every frame lays out the whole table, which stutters beyond this

export const EMPTY = <span className="muted">—</span>

export function formatSize(bytes) {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 ** 2) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 ** 2).toFixed(1)} MB`
}

// The Swedish locale formats as "2026-12-28 13:26": compact and even in width.
export function formatDate(value) {
  return new Date(value).toLocaleString('sv-SE', { dateStyle: 'short', timeStyle: 'short' })
}

export function StatusCode({ code }) {
  return <span className={`status status-${Math.floor(code / 100)}`}>{code}</span>
}

const SORT_ICONS = { asc: ArrowUp, desc: ArrowDown }

export function SortableHeader({ name, label, number, order, onSort }) {
  const Icon = SORT_ICONS[order] ?? ChevronsUpDown
  return (
    <th className={number && 'number'} aria-sort={order ? `${order}ending` : undefined}>
      <button className="sort" onClick={() => onSort(name)}>
        <span>{label}</span>
        <Icon aria-hidden="true" />
      </button>
    </th>
  )
}

// RemoveButton opens the confirmation for removing the row that name identifies.
export function RemoveButton({ name, title, onClick }) {
  return (
    <button
      className="row-button remove"
      aria-label={`Remove ${name}`}
      aria-haspopup="dialog"
      title={title}
      onClick={(event) => {
        event.stopPropagation() // the row toggles its details
        onClick()
      }}
    >
      <Trash2 aria-hidden="true" />
    </button>
  )
}

// TableWrap frames a table and lets it scroll sideways. It is dimmed while loading.
export function TableWrap({ rowCount, loading, children }) {
  const className = ['table-wrap', loading && 'loading', rowCount > MAX_ANIMATED_ROWS && 'instant']
  return <div className={className.filter(Boolean).join(' ')} aria-busy={loading}>{children}</div>
}

export function RowLimit({ value, onChange }) {
  return (
    <select
      className="row-limit"
      aria-label="Rows per page"
      title="Rows per page"
      value={value}
      onChange={(event) => onChange(Number(event.target.value))}
    >
      {ROW_LIMITS.map((limit) => (
        <option key={limit} value={limit}>{limit.toLocaleString('en')} rows</option>
      ))}
    </select>
  )
}

// Pagination shows the range of rows on the page. Without onPrevious or onNext, that
// button is disabled.
export function Pagination({ firstRow, rowCount, loading, onPrevious, onNext }) {
  return (
    <nav className="pagination" aria-label="Pages">
      <span>{rowCount > 0 && `${firstRow}–${firstRow + rowCount - 1}`}</span>
      <button className="button" disabled={loading || !onPrevious} onClick={onPrevious || undefined}>Previous</button>
      <button className="button" disabled={loading || !onNext} onClick={onNext || undefined}>Next</button>
    </nav>
  )
}
