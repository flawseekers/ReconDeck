export const LOGGED_OUT = 'logged-out'

// request resolves to a successful response, or throws an error whose message
// can be shown to the user.
export async function request(url, { signal, timeoutMs = 10_000, ...options } = {}) {
  const timeout = AbortSignal.timeout(timeoutMs)
  let response
  try {
    response = await fetch(url, { ...options, signal: signal ? AbortSignal.any([signal, timeout]) : timeout })
  } catch {
    throw new Error('Could not reach the server')
  }
  if (!response.ok) {
    // App shows the login page, also when a session expires while in use.
    if (response.status === 401) window.dispatchEvent(new Event(LOGGED_OUT))
    const body = await response.json().catch(() => null)
    throw new Error(body?.error ?? 'Something went wrong')
  }
  return response
}

export async function postJson(url, body, options) {
  const response = await request(url, {
    ...options,
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  return response.json()
}
