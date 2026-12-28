import { useEffect, useId } from 'react'
import { X } from 'lucide-react'

// Dialog is a form that opens as soon as it is rendered. It closes through
// ref.current.close(), its Cancel and close buttons, or Escape; the last three do
// nothing while busy. action is the submit button.
export default function Dialog({
  ref, title, wide = false, busy = false, cancelable = true, action, onSubmit, onClose, children,
}) {
  const titleId = useId()
  const close = () => ref.current.close()

  useEffect(() => ref.current.showModal(), [ref])

  return (
    <dialog
      ref={ref}
      className={wide ? 'wide' : undefined}
      aria-labelledby={titleId}
      onCancel={(event) => busy && event.preventDefault()}
      onClose={onClose}
    >
      <form
        noValidate
        onSubmit={(event) => {
          event.preventDefault()
          onSubmit()
        }}
      >
        <h2 id={titleId}>{title}</h2>
        <div className="dialog-body">{children}</div>
        <div className="dialog-actions">
          {cancelable && <button type="button" className="button" disabled={busy} onClick={close}>Cancel</button>}
          {action}
        </div>
      </form>
      {/* Last, because the browser focuses the first control when the dialog opens. */}
      <button type="button" className="dialog-close" aria-label="Close" disabled={busy} onClick={close}>
        <X aria-hidden="true" />
      </button>
    </dialog>
  )
}
