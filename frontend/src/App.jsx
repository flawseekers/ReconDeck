import { useEffect, useState } from 'react'
import { Crosshair, Link, LogOut, Radar, Server, Settings } from 'lucide-react'
import { LOGGED_OUT, request } from './api.js'
import LoginPage from './LoginPage.jsx'
import ProfilePage from './ProfilePage.jsx'
import SetupPage from './SetupPage.jsx'
import TargetsPage from './TargetsPage.jsx'
import UrlsPage from './UrlsPage.jsx'
import { usePath } from './usePath.js'

// The paths of the pages. Those of the API resources they show have the same names.
const HOME = { path: '/', label: 'ReconDeck', Icon: Radar }
const PAGES = [
  { path: '/targets', label: 'Targets', Icon: Crosshair },
  { path: '/urls', label: 'Gathered URLs', Icon: Link },
  { path: '/services', label: 'Scanned Services', Icon: Server },
]
const PROFILE = { path: '/profile', label: 'Profile Settings', Icon: Settings } // at the end of the sidebar

export default function App() {
  const [user, setUser] = useState(undefined) // undefined until checked, null when logged out
  const [setupRequired, setSetupRequired] = useState(false) // until there is a user

  useEffect(() => {
    const showLogin = () => setUser(null)
    window.addEventListener(LOGGED_OUT, showLogin)
    async function checkUser() {
      const { required } = await (await request('/api/auth/setup')).json()
      setSetupRequired(required)
      if (required) return
      const { username } = await (await request('/api/auth/me')).json()
      setUser(username)
    }
    checkUser().catch(showLogin)
    return () => window.removeEventListener(LOGGED_OUT, showLogin)
  }, [])

  if (setupRequired) {
    return (
      <SetupPage
        onLogin={(username) => {
          setUser(username)
          setSetupRequired(false)
        }}
      />
    )
  }
  if (user === undefined) return null
  if (user === null) return <LoginPage onLogin={setUser} />
  return <Dashboard user={user} onLogout={() => setUser(null)} />
}

function NavLink({ page: { path, label, Icon }, className = 'nav-item', currentPath, navigate }) {
  function handleClick(event) {
    if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return // e.g. opens a new tab
    event.preventDefault()
    navigate(path)
  }

  return (
    <a className={className} href={path} aria-current={path === currentPath ? 'page' : undefined} onClick={handleClick}>
      <Icon aria-hidden="true" />
      <span>{label}</span>
    </a>
  )
}

function Dashboard({ user, onLogout }) {
  const [path, navigate] = usePath()
  const [notice, setNotice] = useState('')

  useEffect(() => {
    if (!notice) return
    const timer = setTimeout(() => setNotice(''), 4000)
    return () => clearTimeout(timer)
  }, [notice])

  const page = [HOME, ...PAGES, PROFILE].find((candidate) => candidate.path === path)
  const title = page?.label ?? 'Page not found'
  useEffect(() => {
    document.title = page === HOME ? HOME.label : `${title} · ${HOME.label}`
    return () => { document.title = HOME.label } // for the login page
  }, [page, title])

  async function logOut() {
    try {
      await request('/api/auth/logout', { method: 'POST' })
      onLogout()
    } catch (err) {
      setNotice(err.message)
    }
  }

  return (
    <>
      <nav className="sidebar" aria-label="Main">
        <NavLink page={HOME} className="nav-item brand" currentPath={path} navigate={navigate} />
        {PAGES.map((item) => <NavLink key={item.path} page={item} currentPath={path} navigate={navigate} />)}
        <NavLink page={PROFILE} className="nav-item profile" currentPath={path} navigate={navigate} />
        <button className="nav-item" title={`Logged in as ${user}`} onClick={logOut}>
          <LogOut aria-hidden="true" />
          <span>Log out</span>
        </button>
      </nav>

      <main>
        {path === '/targets' && <TargetsPage onNotice={setNotice} />}
        {path === '/urls' && <UrlsPage onNotice={setNotice} />}
        {path === PROFILE.path && <ProfilePage onNotice={setNotice} />}
        {!page && (
          <div className="page">
            <header className="page-header"><h1>{title}</h1></header>
            <p className="muted">There is no page at {path}.</p>
          </div>
        )}
      </main>

      <div className="toast" role="status">
        {notice && <p>{notice}</p>}
      </div>
    </>
  )
}
