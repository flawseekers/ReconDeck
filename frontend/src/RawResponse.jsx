import { useEffect, useMemo, useState } from 'react'
import { request } from './api.js'

const MAX_RESPONSE_CHARS = 500_000 // larger responses make the page sluggish
// Enough for one character more than that, at up to 3 bytes each, even if the last is cut off.
const MAX_RESPONSE_BYTES = 3 * (MAX_RESPONSE_CHARS + 2)

// splitResponse separates the headers of each redirect and of the final response
// from the body. Joined again, the parts are the original text.
function splitResponse(text) {
  const heads = []
  let body = text
  while (body.startsWith('HTTP/')) {
    const end = body.indexOf('\r\n\r\n')
    const head = end < 0 ? body : body.slice(0, end + 4)
    heads.push(head)
    body = body.slice(head.length)
    if (!/^HTTP\/\S+ 3/.test(head)) break // only a redirect is followed by more headers
  }
  return { heads, body }
}

function ResponseHead({ head }) {
  const [statusLine, ...headers] = head.split('\r\n')
  return (
    <pre className="response-head">
      <span className="status-line">{statusLine}</span>
      {headers.map((header, i) => {
        const colon = Math.max(header.indexOf(':'), 0)
        return (
          <span key={i}>
            {'\r\n'}
            <span className="header-name">{header.slice(0, colon)}</span>
            {header.slice(colon)}
          </span>
        )
      })}
    </pre>
  )
}

// RawResponse shows the raw HTTP response at an API URL; name says what it belongs to.
export default function RawResponse({ url, name }) {
  const [text, setText] = useState(null)
  const [error, setError] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    const { signal } = controller
    request(url, { signal, headers: { Range: `bytes=0-${MAX_RESPONSE_BYTES - 1}` } })
      .then((response) => response.text())
      .then(setText)
      .catch((err) => signal.aborted || setError(err.message))
    return () => controller.abort()
  }, [url])

  const response = useMemo(() => text !== null && splitResponse(text.slice(0, MAX_RESPONSE_CHARS)), [text])

  if (error) return <p className="page-error" role="alert">{error}</p>
  if (!response) return <p className="muted">Loading…</p>
  return (
    <>
      <div className="response" tabIndex={0} role="group" aria-label={`Raw HTTP response of ${name}`}>
        <div>
          {response.heads.map((head, i) => <ResponseHead key={i} head={head} />)}
          {response.body && <pre>{response.body}</pre>}
        </div>
      </div>
      {text.length > MAX_RESPONSE_CHARS && (
        <p className="muted">
          Showing the first {MAX_RESPONSE_CHARS.toLocaleString('en')} characters.{' '}
          <a href={url} target="_blank" rel="noreferrer">Open the full response</a>
        </p>
      )}
    </>
  )
}
