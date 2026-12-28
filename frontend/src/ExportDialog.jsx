import { useRef, useState } from 'react'
import { downloadCsv, toCsv } from './csv.js'
import Dialog from './Dialog.jsx'

// ExportDialog downloads the given rows as CSV, with the columns the user picks.
export default function ExportDialog({ columns, rows, filename, onClose }) {
  const dialogRef = useRef(null)
  const [included, setIncluded] = useState([columns[0].name]) // the first column identifies the row
  const selected = columns.filter(({ name }) => included.includes(name))

  function toggle(name) {
    setIncluded(included.includes(name) ? included.filter((other) => other !== name) : [...included, name])
  }

  function handleSubmit() {
    downloadCsv(filename, toCsv(selected, rows))
    dialogRef.current.close()
  }

  return (
    <Dialog
      ref={dialogRef}
      title="Export to CSV"
      action={<button className="button primary" disabled={selected.length === 0}>Export</button>}
      onSubmit={handleSubmit}
      onClose={onClose}
    >
      <p>
        Exports the {rows.length === 1 ? 'row' : `${rows.length.toLocaleString('en')} rows`} shown on this page, in
        the current order.
      </p>
      <fieldset className="column-choices">
        <legend>Columns</legend>
        {columns.map(({ name, label }) => (
          <label key={name}>
            <input type="checkbox" checked={included.includes(name)} onChange={() => toggle(name)} />
            {label}
          </label>
        ))}
      </fieldset>
    </Dialog>
  )
}
