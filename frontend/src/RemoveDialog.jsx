import { useRef, useState } from 'react'
import { request } from './api.js'
import Dialog from './Dialog.jsx'

// RemoveDialog asks for confirmation and then deletes the resource at an API URL.
// children say what will be removed.
export default function RemoveDialog({ title, url, onRemoved, onClose, children }) {
  const dialogRef = useRef(null)
  const [error, setError] = useState('')
  const [removing, setRemoving] = useState(false)

  async function remove() {
    setError('')
    setRemoving(true)
    try {
      await request(url, { method: 'DELETE' })
      onRemoved()
      dialogRef.current?.close()
    } catch (err) {
      setError(err.message)
      setRemoving(false)
    }
  }

  return (
    <Dialog
      ref={dialogRef}
      title={title}
      busy={removing}
      action={<button className="button danger" disabled={removing}>{removing ? 'Removing…' : 'Remove'}</button>}
      onSubmit={remove}
      onClose={onClose}
    >
      <p>{children}</p>
      <p className="error" role="alert">{error}</p>
    </Dialog>
  )
}
