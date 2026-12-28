import { memo, useEffect, useState } from 'react'
import { Download, Plus } from 'lucide-react'
import AddUrlsDialog from './AddUrlsDialog.jsx'
import { request } from './api.js'
import ExpandableRow from './ExpandableRow.jsx'
import ExportDialog from './ExportDialog.jsx'
import RawResponse from './RawResponse.jsx'
import RemoveDialog from './RemoveDialog.jsx'
import { localTimezone } from './search.js'
import {
  DEFAULT_ROW_LIMIT, EMPTY, formatDate, formatSize, Pagination, RemoveButton, RowLimit, SortableHeader, StatusCode,
  TableWrap,
} from './table.jsx'
import UrlSearch, { SEARCH_HELP } from './UrlSearch.jsx'

// The names are the backend's sort columns. The column without a width takes up the
// remaining space. Those with a value can be exported.
const COLUMNS = [
  { name: 'url', label: 'URL', value: (row) => row.url },
  { name: 'status_code', label: 'Status Code', width: 96, value: (row) => row.status_code },
  { name: 'content_type', label: 'Content-Type', width: '18%', value: (row) => row.content_type },
  {
    name: 'response_size_bytes',
    label: 'Response Size',
    csvLabel: 'Response Size (bytes)',
    width: 118,
    number: true,
    value: (row) => row.response_size_bytes,
  },
  { name: 'created_at', label: 'Created At', width: 136, number: true },
]
const EXPORT_COLUMNS = COLUMNS.filter(({ value }) => value)

// Memoized so that opening a dialog does not render every row again.
const UrlRow = memo(function UrlRow({ row, onRemove }) {
  return (
    <ExpandableRow
      name={row.url}
      expandable={row.raw_response_path !== null}
      columnCount={COLUMNS.length + 2}
      details={(
        <div className="tab-panel">
          <RawResponse url={`/api/urls/${row.id}/response`} name={row.url} />
        </div>
      )}
    >
      <td className="main-cell" title={row.url}>{row.url}</td>
      <td>{row.status_code === null ? EMPTY : <StatusCode code={row.status_code} />}</td>
      <td className="quiet" title={row.content_type ?? undefined}>{row.content_type ?? EMPTY}</td>
      <td className="quiet number">
        {row.response_size_bytes === null ? EMPTY : formatSize(row.response_size_bytes)}
      </td>
      <td className="quiet number">{row.created_at === null ? EMPTY : formatDate(row.created_at)}</td>
      <td><RemoveButton name={row.url} title="Remove URL" onClick={() => onRemove(row)} /></td>
    </ExpandableRow>
  )
})

// onNotice shows a short message.
export default function UrlsPage({ onNotice }) {
  // All of these apply in the database query.
  const [view, setView] = useState({
    q: '', hostname: '', sort: 'created_at', order: 'desc', limit: DEFAULT_ROW_LIMIT, page: 0,
  })
  const [data, setData] = useState(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const [adding, setAdding] = useState(false)
  const [exporting, setExporting] = useState(false)
  const [rowToRemove, setRowToRemove] = useState(null) // while asking for confirmation
  const [reloads, setReloads] = useState(0)
  const { q, hostname, sort, order, limit, page } = view
  const rows = data?.items

  useEffect(() => {
    const controller = new AbortController() // drops requests that are out of date
    const { signal } = controller
    setLoading(true)
    request(`/api/urls?${new URLSearchParams({ ...view, tz: localTimezone() })}`, { signal })
      .then((response) => response.json())
      .then((result) => {
        setData(result)
        setError('')
      })
      .catch((err) => signal.aborted || setError(err.message))
      .finally(() => signal.aborted || setLoading(false))
    return () => controller.abort()
  }, [view, reloads])

  function applySearch(next) {
    setView((current) =>
      next.q === current.q && next.hostname === current.hostname ? current : { ...current, ...next, page: 0 },
    )
  }

  function applySort(column) {
    setView({ ...view, sort: column, order: sort === column && order === 'asc' ? 'desc' : 'asc', page: 0 })
  }

  function closeDialog() {
    setAdding(false)
    setReloads(reloads + 1) // also after a cancellation, which keeps the URLs stored until then
  }

  return (
    <div className="page">
      <header className="page-header">
        <h1>Gathered URLs</h1>
        <button className="button add toolbar" aria-haspopup="dialog" onClick={() => setAdding(true)}>
          <Plus aria-hidden="true" />
          Add URLs
        </button>
        <button
          className="button primary toolbar"
          aria-haspopup="dialog"
          disabled={!rows?.length}
          onClick={() => setExporting(true)}
        >
          <Download aria-hidden="true" />
          Export
        </button>
        <RowLimit value={limit} onChange={(value) => setView({ ...view, limit: value, page: 0 })} />
        <UrlSearch hostname={hostname} onChange={applySearch} />
      </header>
      {error && <p className="page-error" role="alert">{error}</p>}
      {!rows && !error && <p className="muted">Loading…</p>}
      {rows?.length === 0 && (
        <p className="muted" role="status">{q || hostname ? `No matching URLs. ${SEARCH_HELP}` : 'No URLs yet.'}</p>
      )}
      {rows?.length > 0 && (
        <TableWrap rowCount={rows.length} loading={loading}>
          <table className="urls">
            <colgroup>
              <col style={{ width: 36 }} />
              {COLUMNS.map(({ name, width }) => <col key={name} style={{ width }} />)}
              <col style={{ width: 40 }} />
            </colgroup>
            <thead>
              <tr>
                <th><span className="visually-hidden">Raw response</span></th>
                {COLUMNS.map((column) => (
                  <SortableHeader
                    key={column.name}
                    {...column}
                    order={sort === column.name ? order : null}
                    onSort={applySort}
                  />
                ))}
                <th><span className="visually-hidden">Remove</span></th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => <UrlRow key={row.id} row={row} onRemove={setRowToRemove} />)}
            </tbody>
          </table>
        </TableWrap>
      )}
      {rows && (page > 0 || data.has_more) && (
        <Pagination
          firstRow={page * limit + 1}
          rowCount={rows.length}
          loading={loading}
          onPrevious={page > 0 && (() => setView({ ...view, page: page - 1 }))}
          onNext={data.has_more && (() => setView({ ...view, page: page + 1 }))}
        />
      )}
      {adding && <AddUrlsDialog onClose={closeDialog} />}
      {rowToRemove && (
        <RemoveDialog
          title="Remove URL"
          url={`/api/urls/${rowToRemove.id}`}
          onRemoved={() => {
            // Leave the last page along with its last URL.
            if (rows.length === 1 && page > 0) setView({ ...view, page: page - 1 })
            else setReloads(reloads + 1)
            onNotice(`${rowToRemove.url} removed`)
          }}
          onClose={() => setRowToRemove(null)}
        >
          <strong>{rowToRemove.url}</strong> will be permanently removed, along with its saved response.
        </RemoveDialog>
      )}
      {exporting && (
        <ExportDialog
          columns={EXPORT_COLUMNS}
          rows={rows}
          filename={`urls-${formatDate(new Date()).slice(0, 10)}.csv`}
          onClose={() => setExporting(false)}
        />
      )}
    </div>
  )
}
