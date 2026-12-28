import { useState } from 'react'
import { Radar } from 'lucide-react'
import { postJson } from './api.js'

export default function LoginPage({ onLogin }) {
  const [error, setError] = useState('')
  const [submitting, setSubmitting] = useState(false)

  async function handleSubmit(event) {
    event.preventDefault()
    const form = event.currentTarget
    const { username, password } = Object.fromEntries(new FormData(form))
    if (!username.trim() || !password) {
      setError('Enter your username and password')
      return
    }
    setError('')
    setSubmitting(true)
    try {
      const user = await postJson('/api/auth/login', { username, password })
      onLogin(user.username)
    } catch (err) {
      setError(err.message)
      setSubmitting(false)
      form.elements.password.select()
    }
  }

  return (
    <div className="login-page">
      <form className="card" onSubmit={handleSubmit} noValidate>
        <h1>
          <Radar aria-hidden="true" />
          ReconDeck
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
          autoComplete="current-password"
          aria-describedby="login-error"
        />
        <p id="login-error" className="error" role="alert">
          {error}
        </p>
        <button className="button primary" disabled={submitting}>
          {submitting ? 'Logging in…' : 'Log in'}
        </button>
      </form>
    </div>
  )
}
