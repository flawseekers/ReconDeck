import { useEffect, useRef, useState } from 'react'
import { postJson } from './api.js'
import Dialog from './Dialog.jsx'

const MAX_URLS = 100 // maxURLs in the backend
const TIMEOUT_MS = 6 * 60_000 // submitURLsTimeout in the backend

const STATUS_LABELS = {
  stored: 'Stored',
  duplicate: 'Already stored',
  filtered: 'Not stored: same response as a random path',
  failed: 'Failed',
}

function Results({ results }) {
  const stored = results.filter(({ status }) => status === 'stored').length
  return (
    <>
      <p role="status">{stored} of {results.length} stored.</p>
      <ul className="url-results" tabIndex={0} aria-label="Results">
        {results.map(({ url, status, error }, i) => (
          <li key={i}>
            <span className="url">{url}</span>
            <span className={`url-status ${status}`}>{STATUS_LABELS[status]}{error && `: ${error}`}</span>
          </li>
        ))}
      </ul>
    </>
  )
}

export default function AddUrlsDialog({ onClose }) {
  const dialogRef = useRef(null)
  const inputRef = useRef(null)
  const controllerRef = useRef(null)
  const [text, setText] = useState('')
  const [error, setError] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [results, setResults] = useState(null)

  // Closing the dialog stops the URLs that are still being processed.
  useEffect(() => () => controllerRef.current?.abort(), [])

  async function handleSubmit() {
    if (submitting) return

    const urls = text.split(/[\r\n]+/).map((line) => line.trim()).filter(Boolean)
    if (urls.length === 0 || urls.length > MAX_URLS) {
      setError(urls.length === 0 ? 'Enter at least one URL' : `Enter at most ${MAX_URLS} URLs; there are ${urls.length}`)
      inputRef.current.focus()
      return
    }

    const controller = new AbortController()
    controllerRef.current = controller
    setError('')
    setSubmitting(true)
    try {
      setResults(await postJson('/api/urls', urls, { signal: controller.signal, timeoutMs: TIMEOUT_MS }))
    } catch (err) {
      if (controller.signal.aborted) return
      setError(err.message)
    }
    setSubmitting(false)
  }

  if (results) {
    return (
      <Dialog
        ref={dialogRef}
        title="Add URLs"
        wide
        cancelable={false}
        action={<button key="done" className="button primary" autoFocus>Done</button>}
        onSubmit={() => dialogRef.current.close()}
        onClose={onClose}
      >
        <Results results={results} />
      </Dialog>
    )
  }

  return (
    <Dialog
      ref={dialogRef}
      title="Add URLs"
      wide
      action={<button className="button add" disabled={submitting}>{submitting ? 'Submitting…' : 'Submit'}</button>}
      onSubmit={handleSubmit}
      onClose={onClose}
    >
      <label htmlFor="urls">URLs, one per line</label>
      <textarea
        ref={inputRef}
        id="urls"
        rows={8}
        value={text}
        onChange={(event) => {
          setText(event.target.value)
          setError('')
        }}
        placeholder={'https://example.com/page-1\nhttps://example.org/page-2'}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        wrap="off"
        readOnly={submitting}
        aria-invalid={Boolean(error)}
        aria-describedby="urls-error"
      />
      <p id="urls-error" className="error" role="alert">{error}</p>
    </Dialog>
  )
}
