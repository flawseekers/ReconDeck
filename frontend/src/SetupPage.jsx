import { useState } from 'react'
import { Radar } from 'lucide-react'
import { postJson } from './api.js'

// SetupPage creates the first account, which is then logged in.
export default function SetupPage({ onLogin }) {
  const [error, setError] = useState('')
  const [submitting, setSubmitting] = useState(false)

  async function handleSubmit(event) {
    event.preventDefault()
    const { username, password, confirmation } = Object.fromEntries(new FormData(event.currentTarget))
    if (!username.trim() || !password || !confirmation) {
      setError('Fill in all fields')
      return
    }
    if (password !== confirmation) {
      setError('The passwords do not match')
      return
    }
    setError('')
    setSubmitting(true)
    try {
      const user = await postJson('/api/auth/setup', { username, password })
      onLogin(user.username)
    } catch (err) {
      setError(err.message)
      setSubmitting(false)
    }
  }

  return (
    <div className="login-page">
      <form className="card" onSubmit={handleSubmit} noValidate>
        <h1>
          <Radar aria-hidden="true" />
          Set up ReconDeck
        </h1>
        <label htmlFor="username">Username</label>
        <input
          id="username"
          name="username"
          autoComplete="username"
          autoCapitalize="none"
          spellCheck={false}
          autoFocus
        />
        <label htmlFor="password">Password</label>
        <input
          id="password"
          name="password"
          type="password"
          autoComplete="new-password"
          aria-describedby="setup-error"
        />
        <label htmlFor="confirmation">Confirm Password</label>
        <input
          id="confirmation"
          name="confirmation"
          type="password"
          autoComplete="new-password"
          aria-describedby="setup-error"
        />
        <p id="setup-error" className="error" role="alert">
          {error}
        </p>
        <button className="button primary" disabled={submitting}>
          {submitting ? 'Creating account…' : 'Create account'}
        </button>
      </form>
    </div>
  )
}
