import { useEffect, useState } from 'react'
import { ChevronRight } from 'lucide-react'

const CLOSE_MS = 150 // matches the transition of .details

// ExpandableRow is a table row that starts with a button to show details below it. name
// says what the row is about, children are its other cells. The details are mounted
// only while they show.
export default function ExpandableRow({ name, expandable, columnCount, details, children }) {
  const [open, setOpen] = useState(false)
  const [detailsShown, setDetailsShown] = useState(false) // stays true while they close

  useEffect(() => {
    if (open || !detailsShown) return
    const timer = setTimeout(() => setDetailsShown(false), CLOSE_MS)
    return () => clearTimeout(timer)
  }, [open, detailsShown])

  function toggle() {
    setOpen(!open)
    if (!open) setDetailsShown(true)
  }

  function handleRowClick() {
    // Selecting text to copy it should not toggle the row.
    if (expandable && window.getSelection().isCollapsed) toggle()
  }

  return (
    <>
      <tr className={[expandable && 'expandable', open && 'open'].filter(Boolean).join(' ')} onClick={handleRowClick}>
        <td>
          <button
            className="row-button expand"
            aria-expanded={open}
            aria-label={`Details of ${name}`}
            title={expandable ? undefined : 'No data yet'}
            disabled={!expandable}
            onClick={(event) => {
              event.stopPropagation() // the row toggles too
              toggle()
            }}
          >
            <ChevronRight aria-hidden="true" />
          </button>
        </td>
        {children}
      </tr>
      {detailsShown && (
        <tr>
          <td className="details-cell" colSpan={columnCount}>
            <div className={open ? 'details' : 'details closing'} inert={!open}>
              <div>{details}</div>
            </div>
          </td>
        </tr>
      )}
    </>
  )
}
