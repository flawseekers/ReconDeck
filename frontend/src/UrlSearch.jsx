import { useEffect, useId, useState } from 'react'
import { Search, X } from 'lucide-react'
import { request } from './api.js'
import { MAX_SEARCH_LENGTH, normalizeSearch, SEARCH_DEBOUNCE_MS } from './search.js'

const SUGGEST_DEBOUNCE_MS = 200

export const SEARCH_HELP =
  'Every word must match. Limit a word to one column with host:, url:, status:, type:, size: or date:, e.g. status:4xx or type:json.'

// UrlSearch searches all columns while typing, and suggests hostnames. Choosing one
// limits the table to exactly that hostname. onChange gets { q, hostname }, of which at
// most one is set.
export default function UrlSearch({ hostname, onChange }) {
  const id = useId()
  const [text, setText] = useState('')
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(-1) // index of the highlighted suggestion
  const [suggestions, setSuggestions] = useState({ hostnames: [], more: false })
  const { hostnames, more } = suggestions
  const chosen = hostname !== '' && text === hostname
  const query = chosen ? '' : text.trim() // reopening offers every hostname
  const listShown = open && hostnames.length > 0

  function search() {
    if (!chosen) onChange({ q: normalizeSearch(text), hostname: '' })
  }

  useEffect(() => {
    const timer = setTimeout(search, SEARCH_DEBOUNCE_MS)
    return () => clearTimeout(timer)
  }, [text]) // only typing restarts the wait, not new suggestions

  useEffect(() => {
    if (!open) return
    const controller = new AbortController()
    const { signal } = controller
    const timer = setTimeout(async () => {
      let result = { items: [], has_more: false }
      try {
        result = await (await request(`/api/urls/hostnames?${new URLSearchParams({ q: query })}`, { signal })).json()
      } catch {
        // Searching works without suggestions, and the table reports errors.
      }
      if (signal.aborted) return
      setSuggestions({ hostnames: result.items.map((item) => item.hostname), more: result.has_more })
      setActive(-1)
    }, query ? SUGGEST_DEBOUNCE_MS : 0)
    return () => {
      controller.abort()
      clearTimeout(timer)
    }
  }, [open, query])

  useEffect(() => {
    if (listShown) document.getElementById(`${id}-${active}`)?.scrollIntoView({ block: 'nearest' })
  }, [id, listShown, active])

  function choose(value) {
    setText(value)
    setOpen(false)
    setActive(-1)
    onChange({ q: '', hostname: value })
  }

  function handleKeyDown(event) {
    if (event.key === 'Escape') {
      if (listShown) setOpen(false)
      else choose('')
    } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault()
      if (!open) setOpen(true)
      else if (listShown) {
        const last = hostnames.length - 1
        if (event.key === 'ArrowDown') setActive(active === last ? 0 : active + 1)
        else setActive(active <= 0 ? last : active - 1)
      }
    } else if (event.key === 'Enter') {
      if (listShown && active >= 0) choose(hostnames[active])
      else {
        setOpen(false)
        search()
      }
    }
  }

  return (
    <div className="search">
      <Search aria-hidden="true" />
      <input
        type="text"
        role="combobox"
        aria-label="Search URLs"
        aria-autocomplete="list"
        aria-expanded={listShown}
        aria-controls={`${id}-list`}
        aria-activedescendant={listShown && active >= 0 ? `${id}-${active}` : undefined}
        placeholder="Search, or filter: status:404"
        title={SEARCH_HELP}
        maxLength={MAX_SEARCH_LENGTH}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        value={text}
        onFocus={() => setOpen(true)}
        onClick={() => setOpen(true)}
        onBlur={() => setOpen(false)}
        onChange={(event) => {
          setText(event.target.value)
          setOpen(true)
          setActive(-1) // Enter must not choose a suggestion for the earlier text
        }}
        onKeyDown={handleKeyDown}
      />
      {text && (
        <button
          type="button"
          aria-label="Clear search"
          onMouseDown={(event) => event.preventDefault()} // keeps the focus in the input
          onClick={() => choose('')}
        >
          <X aria-hidden="true" />
        </button>
      )}
      {listShown && (
        <div className="options" onMouseDown={(event) => event.preventDefault()}>
          <p className="muted" aria-hidden="true">Hostnames</p>
          <ul role="listbox" id={`${id}-list`} aria-label="Hostnames">
            {hostnames.map((option, i) => (
              <li
                key={option}
                id={`${id}-${i}`}
                role="option"
                aria-selected={option === hostname}
                className={i === active ? 'active' : undefined}
                onMouseMove={() => setActive(i)}
                onClick={() => choose(option)}
              >
                {option}
              </li>
            ))}
          </ul>
          {more && <p className="muted">Type to find more hostnames.</p>}
        </div>
      )}
    </div>
  )
}
