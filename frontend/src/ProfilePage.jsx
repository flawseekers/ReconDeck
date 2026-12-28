import { useEffect, useRef, useState } from 'react'
import { Copy, RefreshCw } from 'lucide-react'
import { request } from './api.js'
import Dialog from './Dialog.jsx'

const API_KEY_URL = '/api/auth/api-key'

function RegenerateDialog({ onRegenerated, onClose }) {
  const dialogRef = useRef(null)
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)

  async function regenerate() {
    setError('')
    setSaving(true)
    try {
      const { api_key } = await (await request(API_KEY_URL, { method: 'POST' })).json()
      onRegenerated(api_key)
      dialogRef.current?.close()
    } catch (err) {
      setError(err.message)
      setSaving(false)
    }
  }

  return (
    <Dialog
      ref={dialogRef}
      title="Regenerate API key"
      busy={saving}
      action={<button className="button danger" disabled={saving}>{saving ? 'Regenerating…' : 'Regenerate'}</button>}
      onSubmit={regenerate}
      onClose={onClose}
    >
      <p>A new API key replaces the current one, which stops working immediately. This cannot be undone.</p>
      <p className="error" role="alert">{error}</p>
    </Dialog>
  )
}

function ApiKey({ onNotice }) {
  const inputRef = useRef(null)
  const [apiKey, setApiKey] = useState(null) // null until loaded, empty if there is none
  const [error, setError] = useState('')
  const [confirming, setConfirming] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    const { signal } = controller
    request(API_KEY_URL, { signal })
      .then((response) => response.json())
      .then(({ api_key }) => setApiKey(api_key))
      .catch((err) => signal.aborted || setError(err.message))
    return () => controller.abort()
  }, [])

  function copy() {
    // navigator.clipboard does not exist on plain HTTP, which is the default setup.
    inputRef.current.select()
    onNotice(document.execCommand('copy') ? 'API key copied' : 'Could not copy the API key')
  }

  return (
    <section className="settings">
      <h2>API key</h2>
      <label htmlFor="api-key">Current API key</label>
      <div className="api-key">
        <input
          ref={inputRef}
          id="api-key"
          value={apiKey ?? ''}
          placeholder={apiKey === '' ? 'No API key yet' : undefined}
          readOnly
          autoComplete="off"
          spellCheck={false}
        />
        <button type="button" className="button toolbar" disabled={!apiKey} onClick={copy}>
          <Copy aria-hidden="true" />
          Copy
        </button>
      </div>
      <p className="error" role="alert">{error}</p>
      <button type="button" className="button toolbar" disabled={apiKey === null} onClick={() => setConfirming(true)}>
        <RefreshCw aria-hidden="true" />
        Regenerate
      </button>
      {confirming && (
        <RegenerateDialog
          onRegenerated={(key) => {
            setApiKey(key)
            onNotice('API key regenerated')
          }}
          onClose={() => setConfirming(false)}
        />
      )}
    </section>
  )
}

function ChangePassword({ onNotice }) {
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)

  async function handleSubmit(event) {
    event.preventDefault()
    const form = event.currentTarget
    const { current, password, confirmation } = Object.fromEntries(new FormData(form))
    if (!current || !password || !confirmation) {
      setError('Fill in all fields')
      return
    }
    if (password !== confirmation) {
      setError('The passwords do not match')
      return
    }
    setError('')
    setSaving(true)
    try {
      await request('/api/auth/password', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ current_password: current, new_password: password }),
      })
      form.reset()
      onNotice('Password changed')
    } catch (err) {
      setError(err.message)
    }
    setSaving(false)
  }

  return (
    <form className="settings" onSubmit={handleSubmit} noValidate>
      <h2>Change password</h2>
      <p className="muted">This logs you out on all other devices.</p>
      <label htmlFor="current">Current password</label>
      <input id="current" name="current" type="password" autoComplete="current-password" aria-describedby="password-error" />
      <label htmlFor="password">New password</label>
      <input id="password" name="password" type="password" autoComplete="new-password" aria-describedby="password-error" />
      <label htmlFor="confirmation">Confirm new password</label>
      <input id="confirmation" name="confirmation" type="password" autoComplete="new-password" aria-describedby="password-error" />
      <p id="password-error" className="error" role="alert">{error}</p>
      <button className="button primary" disabled={saving}>{saving ? 'Saving…' : 'Change password'}</button>
    </form>
  )
}

export default function ProfilePage({ onNotice }) {
  return (
    <div className="page">
      <header className="page-header"><h1>Profile Settings</h1></header>
      <ApiKey onNotice={onNotice} />
      <ChangePassword onNotice={onNotice} />
    </div>
  )
}
