export const MAX_SEARCH_LENGTH = 200 // maxSearchLength in the backend
export const SEARCH_DEBOUNCE_MS = 300

export function normalizeSearch(text) {
  return text.trim().replace(/\s+/g, ' ')
}

// The backend reads the dates in a search in this timezone, as the tables show them.
export function localTimezone() {
  return Intl.DateTimeFormat().resolvedOptions().timeZone
}
