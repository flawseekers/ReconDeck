import { memo, useEffect, useMemo, useState } from 'react'
import { Download, Plus, Search, X } from 'lucide-react'
import AddTargetDialog from './AddTargetDialog.jsx'
import { request } from './api.js'
import ExpandableRow from './ExpandableRow.jsx'
import ExportDialog from './ExportDialog.jsx'
import RemoveDialog from './RemoveDialog.jsx'
import { localTimezone, MAX_SEARCH_LENGTH, normalizeSearch, SEARCH_DEBOUNCE_MS } from './search.js'
import {
  DEFAULT_ROW_LIMIT, EMPTY, formatDate, formatSize, Pagination, RemoveButton, RowLimit, SortableHeader, StatusCode,
  TableWrap,
} from './table.jsx'
import TargetDetails, { DnsRecord } from './TargetDetails.jsx'

const PROBING_REFRESH_MS = 3000
const IDLE_REFRESH_MS = 30_000
const PROBING_WINDOW_MS = 2 * 60_000

const SEARCH_HELP =
  'Every word must match. Limit a word to one column with host:, root:, dns:, status:, type:, title:, tech:, size: or date:, e.g. status:4xx or tech:nginx.'

function listRecords(records) {
  return records.map(({ type, value }) => `${type} ${value}`).join('\n')
}

function listTechnologies(technologies, separator) {
  return technologies.map(({ name, version }) => (version ? `${name} ${version}` : name)).join(separator)
}

// value returns what a column sorts by: a string, a number, or null if empty.
// The CSV export uses it too, unless there is a csvValue. The column without a
// width takes up the remaining space.
const COLUMNS = [
  { name: 'host', label: 'Target', width: '16%', value: (target) => target.hostname },
  { name: 'root', label: 'Root', width: '7%', value: (target) => target.root_domain },
  {
    name: 'dns',
    label: 'DNS Data',
    width: '12%',
    // The first record is the one the table shows.
    value: ({ dns_records: [first] }) => (first ? `${first.type} ${first.value}` : null),
    csvValue: (target) => listRecords(target.dns_records),
  },
  { name: 'status', label: 'Status Code', width: 96, value: (target) => target.status_code },
  { name: 'type', label: 'Content-Type', width: '8%', value: (target) => target.content_type || null },
  { name: 'title', label: 'Title', value: (target) => target.title || null },
  {
    name: 'tech',
    label: 'Technologies',
    width: '13%',
    value: (target) => listTechnologies(target.technologies, ', ') || null,
    csvValue: (target) => listTechnologies(target.technologies, '\n'),
  },
  {
    name: 'size',
    label: 'Response Size',
    csvLabel: 'Response Size (bytes)',
    width: 118,
    number: true,
    value: (target) => target.response_size_bytes,
  },
  {
    name: 'date',
    label: 'Submitted At',
    width: 136,
    number: true,
    value: (target) => (target.created_at === null ? null : Date.parse(target.created_at)),
    csvValue: (target) => (target.created_at === null ? null : formatDate(target.created_at)),
  },
]

// Memoized so that typing in the search box does not render every row again.
const TargetRow = memo(function TargetRow({ target, onRemove }) {
  const records = target.dns_records
  return (
    <ExpandableRow
      name={target.hostname}
      expandable={target.has_response || records.length > 0}
      columnCount={COLUMNS.length + 2}
      details={<TargetDetails target={target} />}
    >
      <td className="main-cell" title={target.hostname}>{target.hostname}</td>
      <td className="quiet" title={target.root_domain}>{target.root_domain}</td>
      <td title={listRecords(records)}>
        {records.length === 0 ? EMPTY : (
          <div className="record-summary">
            <DnsRecord {...records[0]} />
            {records.length > 1 && <span className="record-more">+{records.length - 1}</span>}
          </div>
        )}
      </td>
      <td>
        {target.status_code === null ? EMPTY : <StatusCode code={target.status_code} />}
      </td>
      <td className="quiet" title={target.content_type ?? undefined}>{target.content_type ?? EMPTY}</td>
      <td className="title" title={target.title ?? undefined}>{target.title ?? EMPTY}</td>
      <td className="quiet" title={listTechnologies(target.technologies, '\n')}>
        {listTechnologies(target.technologies, ', ') || EMPTY}
      </td>
      <td className="quiet number">
        {target.response_size_bytes === null ? EMPTY : formatSize(target.response_size_bytes)}
      </td>
      <td className="quiet number">{target.created_at === null ? EMPTY : formatDate(target.created_at)}</td>
      <td>
        <RemoveButton name={target.hostname} title="Remove target" onClick={() => onRemove(target.hostname)} />
      </td>
    </ExpandableRow>
  )
})

const collator = new Intl.Collator('en', { numeric: true })

function compareValues(a, b) {
  return typeof a === 'string' ? collator.compare(a, b) : a - b
}

// Targets without a value go last in both directions; ties are broken by hostname.
function sortTargets(targets, { column, order }) {
  const { value } = COLUMNS.find(({ name }) => name === column)
  const direction = order === 'asc' ? 1 : -1
  return targets.toSorted((a, b) => {
    const valueA = value(a)
    const valueB = value(b)
    if ((valueA === null) !== (valueB === null)) return valueA === null ? 1 : -1
    const difference = valueA === null ? 0 : compareValues(valueA, valueB)
    return direction * (difference || compareValues(a.hostname, b.hostname))
  })
}

// A target without data is only worth watching closely while its probe can
// still be running; one that does not resolve stays empty.
function isProbing(target) {
  return (
    (target.dns_records.length === 0 || target.status_code === null) &&
    Date.now() - new Date(target.created_at) < PROBING_WINDOW_MS
  )
}

// keepUnchanged returns the new page with the current objects of the targets that did not
// change, so that a refresh renders only the rows that did.
function keepUnchanged(current, next) {
  const known = new Map(current?.items.map((target) => [target.hostname, target]))
  const items = next.items.map((target) => {
    const old = known.get(target.hostname)
    return old && JSON.stringify(old) === JSON.stringify(target) ? old : target
  })
  return { ...next, items }
}

// onNotice shows a short message.
export default function TargetsPage({ onNotice }) {
  const [input, setInput] = useState('')
  const [search, setSearch] = useState('') // the input once typing pauses
  const [cursors, setCursors] = useState(['']) // one per page visited; the last is current
  const [limit, setLimit] = useState(DEFAULT_ROW_LIMIT) // rows per page
  const [sort, setSort] = useState({ column: 'date', order: 'desc' })
  const [page, setPage] = useState(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const [hostnameToRemove, setHostnameToRemove] = useState(null) // while asking for confirmation
  const [adding, setAdding] = useState(false)
  const [exporting, setExporting] = useState(false)
  const [reloads, setReloads] = useState(0)
  const cursor = cursors.at(-1)

  function applySort(column) {
    const reverse = sort.column === column && sort.order === 'asc'
    setSort({ column, order: reverse ? 'desc' : 'asc' })
  }

  function applySearch(value) {
    const next = normalizeSearch(value)
    if (next === search) return
    setSearch(next)
    setCursors([''])
  }

  function reloadWithNotice(message) {
    onNotice(message)
    setReloads((count) => count + 1)
  }

  useEffect(() => {
    const timer = setTimeout(() => applySearch(input), SEARCH_DEBOUNCE_MS)
    return () => clearTimeout(timer)
  })

  useEffect(() => {
    const controller = new AbortController() // drops requests that are out of date
    const params = new URLSearchParams({
      tz: localTimezone(),
      limit,
    })
    if (search) params.set('q', search)
    if (cursor) params.set('cursor', cursor)
    let timer

    async function load() {
      let delay = IDLE_REFRESH_MS
      try {
        const data = await (await request(`/api/targets?${params}`, { signal: controller.signal })).json()
        if (controller.signal.aborted) return
        setPage((current) => keepUnchanged(current, data))
        setError('')
        if (data.items.some(isProbing)) delay = PROBING_REFRESH_MS
      } catch (err) {
        if (controller.signal.aborted) return
        setError(err.message)
      }
      setLoading(false)
      timer = setTimeout(refresh, delay)
    }
    function refresh() {
      if (document.hidden) timer = setTimeout(refresh, PROBING_REFRESH_MS)
      else load()
    }

    setLoading(true)
    load()
    return () => {
      controller.abort()
      clearTimeout(timer)
    }
  }, [search, limit, cursor, reloads])

  // Sorts the rows of the current page only; the backend's order never changes.
  const targets = useMemo(() => page && sortTargets(page.items, sort), [page, sort])

  return (
    <div className="page">
      <header className="page-header">
        <h1>Targets</h1>
        <button className="button add toolbar" aria-haspopup="dialog" onClick={() => setAdding(true)}>
          <Plus aria-hidden="true" />
          Add Target
        </button>
        <button
          className="button primary toolbar"
          aria-haspopup="dialog"
          disabled={!targets?.length}
          onClick={() => setExporting(true)}
        >
          <Download aria-hidden="true" />
          Export
        </button>
        <RowLimit
          value={limit}
          onChange={(value) => {
            setLimit(value)
            setCursors([''])
          }}
        />
        <form
          className="search"
          role="search"
          onSubmit={(event) => {
            event.preventDefault()
            applySearch(input)
          }}
        >
          <Search aria-hidden="true" />
          <input
            type="text"
            aria-label="Search targets"
            placeholder="Search, or filter: status:404"
            title={SEARCH_HELP}
            maxLength={MAX_SEARCH_LENGTH}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            value={input}
            onChange={(event) => setInput(event.target.value)}
            onKeyDown={(event) => event.key === 'Escape' && setInput('')}
          />
          {input && (
            <button
              type="button"
              aria-label="Clear search"
              onClick={(event) => {
                setInput('')
                applySearch('')
                event.currentTarget.form.querySelector('input').focus()
              }}
            >
              <X aria-hidden="true" />
            </button>
          )}
        </form>
      </header>
      {error && <p className="page-error" role="alert">{error}</p>}
      {!targets && !error && <p className="muted">Loading…</p>}
      {targets?.length === 0 && !search && <p className="muted">No targets yet.</p>}
      {targets?.length === 0 && search && (
        <p className="muted" role="status">No matching targets. {SEARCH_HELP}</p>
      )}
      {targets?.length > 0 && (
        <TableWrap rowCount={targets.length} loading={loading}>
          <table>
            <colgroup>
              <col style={{ width: 36 }} />
              {COLUMNS.map(({ name, width }) => <col key={name} style={{ width }} />)}
              <col style={{ width: 40 }} />
            </colgroup>
            <thead>
              <tr>
                <th><span className="visually-hidden">Details</span></th>
                {COLUMNS.map((column) => (
                  <SortableHeader
                    key={column.name}
                    {...column}
                    order={sort.column === column.name ? sort.order : null}
                    onSort={applySort}
                  />
                ))}
                <th><span className="visually-hidden">Remove</span></th>
              </tr>
            </thead>
            <tbody>
              {targets.map((target) => (
                <TargetRow key={target.hostname} target={target} onRemove={setHostnameToRemove} />
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {targets && (cursors.length > 1 || page.next_cursor) && (
        <Pagination
          firstRow={(cursors.length - 1) * limit + 1}
          rowCount={targets.length}
          loading={loading}
          onPrevious={cursors.length > 1 && (() => setCursors(cursors.slice(0, -1)))}
          onNext={page.next_cursor && (() => setCursors([...cursors, page.next_cursor]))}
        />
      )}
      {adding && (
        <AddTargetDialog
          onAdded={({ hostname }) => reloadWithNotice(`${hostname} added`)}
          onClose={() => setAdding(false)}
        />
      )}
      {exporting && (
        <ExportDialog
          columns={COLUMNS}
          rows={targets}
          filename={`targets-${formatDate(new Date()).slice(0, 10)}.csv`}
          onClose={() => setExporting(false)}
        />
      )}
      {hostnameToRemove && (
        <RemoveDialog
          title="Remove target"
          url={`/api/targets/${encodeURIComponent(hostnameToRemove)}`}
          onRemoved={() => {
            // Leave the last page along with its last target.
            if (targets.length === 1 && cursors.length > 1) setCursors(cursors.slice(0, -1))
            reloadWithNotice(`${hostnameToRemove} removed`)
          }}
          onClose={() => setHostnameToRemove(null)}
        >
          <strong>{hostnameToRemove}</strong> will be permanently removed, along with its DNS records,
          technologies and HTTP responses.
        </RemoveDialog>
      )}
    </div>
  )
}
