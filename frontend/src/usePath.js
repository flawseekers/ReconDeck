import { useEffect, useState } from 'react'

const currentPath = () => window.location.pathname.replace(/(.)\/+$/, '$1') // "/urls/" is "/urls"

// usePath returns the path in the address bar and a function that opens another one.
export function usePath() {
  const [path, setPath] = useState(currentPath)

  useEffect(() => {
    const update = () => setPath(currentPath()) // the Back and Forward buttons
    window.addEventListener('popstate', update)
    return () => window.removeEventListener('popstate', update)
  }, [])

  function navigate(to) {
    if (to === path) return
    window.history.pushState(null, '', to)
    setPath(to)
  }

  return [path, navigate]
}
