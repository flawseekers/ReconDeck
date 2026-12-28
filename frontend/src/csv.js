function escapeValue(value) {
  let text = String(value ?? '')
  // Spreadsheets run text that starts like this as a formula, and values such as
  // page titles are chosen by the scanned site.
  if (typeof value === 'string' && /^[=+\-@\t\r]/.test(text)) text = `'${text}`
  return /[",\r\n]/.test(text) ? `"${text.replaceAll('"', '""')}"` : text
}

// toCsv returns one line per row, plus a header, with the columns in the given order.
export function toCsv(columns, rows) {
  const lines = [
    columns.map((column) => column.csvLabel ?? column.label),
    ...rows.map((row) => columns.map((column) => (column.csvValue ?? column.value)(row))),
  ]
  return lines.map((line) => `${line.map(escapeValue).join(',')}\r\n`).join('')
}

export function downloadCsv(filename, csv) {
  // Excel only reads the file as UTF-8 if it starts with a byte order mark.
  const url = URL.createObjectURL(new Blob(['\ufeff', csv], { type: 'text/csv;charset=utf-8' }))
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000) // the download has to start first
}
