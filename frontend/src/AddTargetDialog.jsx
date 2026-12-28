import { useRef, useState } from 'react'
import { postJson } from './api.js'
import Dialog from './Dialog.jsx'

// Quick feedback only; the backend does the authoritative validation.
function validate(hostname) {
  if (!hostname) return 'Hostname is required'
  if (/[\s/:@]/.test(hostname) || !hostname.includes('.')) {
    return 'Enter a hostname only, e.g. app.example.com'
  }
  return ''
}

export default function AddTargetDialog({ onAdded, onClose }) {
  const dialogRef = useRef(null)
  const inputRef = useRef(null)
  const [hostname, setHostname] = useState('')
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)

  async function handleSubmit() {
    if (saving) return

    const value = hostname.trim()
    const invalid = validate(value)
    setError(invalid)
    if (invalid) {
      inputRef.current.focus()
      return
    }

    setSaving(true)
    try {
      onAdded(await postJson('/api/targets', { hostname: value }))
      dialogRef.current?.close()
    } catch (err) {
      setError(err.message)
      setSaving(false)
      inputRef.current?.focus()
    }
  }

  return (
    <Dialog
      ref={dialogRef}
      title="Add target"
      busy={saving}
      action={<button className="button add" disabled={saving}>{saving ? 'Saving…' : 'Save'}</button>}
      onSubmit={handleSubmit}
      onClose={onClose}
    >
      <label htmlFor="hostname">Hostname</label>
      <input
        ref={inputRef}
        id="hostname"
        value={hostname}
        onChange={(event) => {
          setHostname(event.target.value)
          setError('')
        }}
        placeholder="app.example.com"
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        readOnly={saving}
        aria-invalid={Boolean(error)}
        aria-describedby="hostname-error"
      />
      <p id="hostname-error" className="error" role="alert">{error}</p>
    </Dialog>
  )
}
