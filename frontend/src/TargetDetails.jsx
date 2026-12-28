import { useId, useState } from 'react'
import RawResponse from './RawResponse.jsx'

const TABS = ['dns', 'tech', 'http']

export function DnsRecord({ type, value }) {
  return (
    <>
      <span className="record-type">{type}</span>
      <span className="record-value">{value}</span>
    </>
  )
}

export default function TargetDetails({ target }) {
  const id = useId()
  const { dns_records: records, technologies } = target
  const [tab, setTab] = useState(records.length > 0 ? 'dns' : 'http')
  // The response is loaded when its tab is first shown, and then kept.
  const [responseShown, setResponseShown] = useState(tab === 'http')

  function select(name) {
    setTab(name)
    if (name === 'http') setResponseShown(true)
  }

  function handleKeyDown(event) {
    if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
    event.preventDefault()
    const step = event.key === 'ArrowRight' ? 1 : -1
    const next = TABS.at((TABS.indexOf(tab) + step) % TABS.length)
    select(next)
    document.getElementById(`${id}-${next}-tab`).focus()
  }

  const tabProps = (name) => ({
    type: 'button',
    role: 'tab',
    id: `${id}-${name}-tab`,
    'aria-controls': `${id}-${name}`,
    'aria-selected': tab === name,
    tabIndex: tab === name ? 0 : -1,
    onClick: () => select(name),
  })
  const panelProps = (name) => ({
    className: 'tab-panel',
    role: 'tabpanel',
    id: `${id}-${name}`,
    'aria-labelledby': `${id}-${name}-tab`,
    hidden: tab !== name,
  })

  return (
    <>
      <div className="tabs" role="tablist" aria-label={`Details of ${target.hostname}`} onKeyDown={handleKeyDown}>
        <button {...tabProps('dns')}>
          DNS Records <span className="tab-count">{records.length}</span>
        </button>
        <button {...tabProps('tech')}>
          Technologies <span className="tab-count">{technologies.length}</span>
        </button>
        <button {...tabProps('http')}>HTTP Response</button>
      </div>
      <div {...panelProps('dns')}>
        {records.length > 0 ? (
          <div className="records" tabIndex={0} role="group" aria-label={`DNS records of ${target.hostname}`}>
            <ul>
              {records.map((record) => (
                <li key={`${record.type} ${record.value}`}>
                  <DnsRecord {...record} />
                </li>
              ))}
            </ul>
          </div>
        ) : (
          <p className="muted">No DNS records found.</p>
        )}
      </div>
      <div {...panelProps('tech')}>
        {technologies.length > 0 ? (
          <div className="records" tabIndex={0} role="group" aria-label={`Technologies of ${target.hostname}`}>
            <ul>
              {technologies.map(({ name, version, category }) => (
                <li key={`${name} ${version}`}>
                  <span className="technology-name">{name}</span>
                  {version && <span className="record-value">{version}</span>}
                  {category && <span className="muted">{category}</span>}
                </li>
              ))}
            </ul>
          </div>
        ) : (
          <p className="muted">No technologies detected.</p>
        )}
      </div>
      <div {...panelProps('http')}>
        {target.title && <p className="response-title">{target.title}</p>}
        {!target.has_response && <p className="muted">No HTTP response saved.</p>}
        {target.has_response && responseShown && (
          <RawResponse url={`/api/targets/${encodeURIComponent(target.hostname)}/response`} name={target.hostname} />
        )}
      </div>
    </>
  )
}
