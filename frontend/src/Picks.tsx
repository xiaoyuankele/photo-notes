import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { ArrowLeft, ArrowRight, ChevronDown, Download, FolderOpen, FolderSearch, Maximize, MessageSquareText, RefreshCw, X, ZoomIn } from 'lucide-react'
import { api, type Session, type Item } from './api'
import './picks.css'

const marks = ['未选', '入选', '备选', '暂缓']
const pageSize = 24
const lastSession = 'darkroom.lastSession'
const message = (e: unknown) => e instanceof Error ? e.message : String(e)
const position = (n: number) => String(n).padStart(2, '0')
type Reference = { id: string; title: string; author: string }
function fromLibrary(): Reference | null {
  try {
    const r = JSON.parse(localStorage.getItem('darkroom-ref') || 'null')
    if (r && [r.id, r.title, r.author].every(v => typeof v === 'string') && r.id) return r
  } catch { /* Only a temporary selection is stored here. */ }
  return null
}

// Keep outstanding writes across tab changes. Serialize updates for the same
// photograph, coalescing intermediate edits while the previous write runs.
const drafts = new Map<string, Item>()
const writes = new Map<string, Promise<void>>()
const failures = new Map<string, string>()
const listeners = new Set<() => void>()
const notify = () => listeners.forEach(fn => fn())
function subscribe(fn: () => void) {
  listeners.add(fn)
  return () => { listeners.delete(fn) }
}
function saveStatus() {
  return failures.values().next().value || (writes.size ? '正在保存…' : '已保存到本机')
}
function save(item: Item) {
  const { id, mark, reason } = item
  drafts.set(id, item)
  failures.delete(id)
  const task = (writes.get(id) || Promise.resolve()).then(async () => {
    if (drafts.get(id) !== item) return
    try {
      await api.setPick(id, mark, reason)
      if (drafts.get(id) === item) drafts.delete(id)
    } catch (e) {
      if (drafts.get(id) === item) failures.set(id, item.path + ' 保存失败，' + message(e))
    } finally {
      if (writes.get(id) === task) writes.delete(id)
      notify()
    }
  })
  writes.set(id, task)
  notify()
}
function SaveState() {
  const status = useSyncExternalStore(subscribe, saveStatus)
  return failures.size ? <span className="ps-error" role="alert">{status}
    <button onClick={() => Array.from(failures.keys()).forEach(id => save(drafts.get(id)!))}>重试保存</button>
  </span> : <span role="status">{status}</span>
}

function Photo({ src, path, full = false }: { src: string; path: string; full?: boolean }) {
  const [failed, setFailed] = useState(false)
  return failed ? <span className="ps-unavailable">无法预览，请检查文件</span> :
    <img src={src} loading={full ? 'eager' : 'lazy'} alt={path} draggable={false} onError={() => setFailed(true)} />
}

export default function Picks({ onReference }: { onReference: (id: string) => void }) {
  const [sessions, setSessions] = useState<Session[]>([])
  const [session, setSession] = useState<Session>()
  const [reference, setReference] = useState<Reference | null>(null)
  const [pending, setPending] = useState(fromLibrary)
  const [items, setItems] = useState<Item[]>([])
  const [filter, setFilter] = useState('全部')
  const [cursor, setCursor] = useState(0)
  const [open, setOpen] = useState(false)
  const [actualSize, setActualSize] = useState(false)
  const [busy, setBusy] = useState('正在读取场次…')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [version, setVersion] = useState(0)
  const root = useRef<HTMLElement>(null)
  const dialog = useRef<HTMLDialogElement>(null)
  const request = useRef(0)
  const moveFocus = useRef(false)
  const filtered = useMemo(() => filter === '全部' ? items : items.filter(p => p.mark === filter), [items, filter])
  const index = Math.max(0, Math.min(cursor, filtered.length - 1))
  const current = filtered[index]
  const page = Math.floor(index / pageSize)
  const pages = Math.ceil(filtered.length / pageSize)
  const start = page * pageSize
  const url = (p: Item, kind: 'thumb' | 'full') => '/media/' + encodeURIComponent(p.id) + '/' + kind + '?v=' + version

  async function load(action: 'open' | 'choose' | 'rescan' | 'relocate', id?: string) {
    const ticket = ++request.current
    setError('')
    setNotice('')
    setBusy(action === 'open' ? '正在读取场次…' : action === 'relocate' ? '正在核对原片位置…' : '正在读取文件夹…')
    try {
      await Promise.all(writes.values())
      if (action === 'relocate' && failures.size) throw new Error('有未保存的记录，请重试保存后再定位。')
      const fresh = action === 'choose' ? await api.chooseFolder() :
        action === 'rescan' && id ? await api.rescan(id) :
        action === 'relocate' && id ? await api.relocate(id) : null
      if ((action === 'choose' || action === 'relocate') && !fresh) return
      const list = (await api.sessions()) || []
      if (request.current !== ticket) return
      let last = ''
      try { last = localStorage.getItem(lastSession) || '' } catch { /* Storage may be disabled. */ }
      const next = fresh || list.find(s => s.id === id) || list.find(s => s.id === last && s.count > 0)
        || list.find(s => s.count > 0) || list[0]
      setSessions(list)
      setSession(next)
      setReference(null)
      setItems([])
      const keepPosition = next && next.id === session?.id
      if (!keepPosition) {
        setFilter('全部')
        setCursor(0)
      }
      if (!next) return
      const photos = (await api.photos(next.id)) || []
      if (request.current !== ticket) return
      setItems(photos.map(p => drafts.get(p.id) || { ...p, mark: p.mark || '未选', reason: p.reason || '' }))
      if (keepPosition && current) {
        const index = photos.filter(p => filter === '全部' || p.mark === filter).findIndex(p => p.id === current.id)
        setCursor(Math.max(0, index))
      }
      if (action === 'relocate') setNotice('已核对并更新场次位置，选片与参考保留在原场次。')
      setVersion(Date.now())
      if (photos.length) {
        try { localStorage.setItem(lastSession, next.id) } catch { /* Session data still lives in SQLite. */ }
      }
      const linked = await api.getReference(next.id)
      if (request.current === ticket) setReference(linked)
    } catch (e) {
      if (request.current === ticket) setError(message(e))
    } finally {
      if (request.current === ticket) setBusy('')
    }
  }

  useEffect(() => {
    void load('open')
    const refreshReference = () => setPending(fromLibrary())
    const warn = (e: BeforeUnloadEvent) => {
      if (drafts.size) { e.preventDefault(); e.returnValue = true }
    }
    window.addEventListener('darkroom-reference', refreshReference)
    window.addEventListener('beforeunload', warn)
    return () => {
      request.current++
      window.removeEventListener('darkroom-reference', refreshReference)
      window.removeEventListener('beforeunload', warn)
    }
  }, [])

  function dismissPending() {
    setPending(null)
    try { localStorage.removeItem('darkroom-ref') } catch { /* May be disabled. */ }
  }
  async function link(next: Reference | null) {
    if (!session) return
    setError('')
    setNotice('')
    setBusy('正在保存场次参考…')
    try {
      await api.setReference(session.id, next?.id || '')
      setReference(next)
      if (next) dismissPending()
    } catch (e) { setError(message(e)) }
    finally { setBusy('') }
  }

  async function exportList() {
    if (!session) return
    setBusy('正在导出…')
    setNotice('')
    setError('')
    try {
      await Promise.all(writes.values())
      if (failures.size) throw new Error('有未保存的记录，请重试保存后再导出。')
      const path = await api.exportPicks(session.id)
      if (path) setNotice('选片清单已导出至 ' + path)
    } catch (e) {
      setError(message(e))
    } finally { setBusy('') }
  }

  function edit(item: Item, changes: Partial<Pick<Item, 'mark' | 'reason'>>) {
    const updated = { ...item, ...changes, changed:false }
    setNotice('')
    setItems(list => list.map(p => p.id === item.id ? updated : p))
    save(updated)
  }

  function move(to: number) {
    if (to < 0 || to >= filtered.length) return
    moveFocus.current = !open
    setCursor(to)
    setActualSize(false)
  }
  function enlarge(n: number) {
    setCursor(n)
    setActualSize(false)
    setOpen(true)
  }
  function close() {
    setOpen(false)
    moveFocus.current = true
  }
  useEffect(() => {
    if (open && current) {
      if (!dialog.current?.open) dialog.current?.showModal()
    } else if (open) {
      setOpen(false)
    } else if (moveFocus.current) {
      moveFocus.current = false
      const el = root.current?.querySelector<HTMLButtonElement>('.ps-active .ps-thumbnail')
      el?.focus({ preventScroll: true })
      el?.scrollIntoView({ block: 'nearest' })
    }
  }, [open, current?.id, page])

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (!current || busy || !root.current?.getClientRects().length || e.defaultPrevented ||
          document.querySelector('dialog[open]:not(.ps-viewer), [role="dialog"]:not(.ps-viewer), .shade') ||
          e.altKey || e.metaKey || e.ctrlKey || e.shiftKey || e.isComposing) return
      const target = e.target as HTMLElement
      if (target.closest('input, select, textarea, [contenteditable=true]')) return
      if (e.key === 'ArrowLeft') move(index - 1)
      else if (e.key === 'ArrowRight') move(index + 1)
      else if (/^[0-3]$/.test(e.key)) {
        if (!e.repeat) edit(current, { mark: marks[Number(e.key)] })
      } else if (e.key === ' ' && !e.repeat && (!target.closest('button') || target.closest('.ps-thumbnail'))) {
        if (open) close()
        else enlarge(index)
      } else return
      e.preventDefault()
    }
    window.addEventListener('keydown', key)
    return () => window.removeEventListener('keydown', key)
  })

  const pagination = pages > 1 && <div className="ps-pagination">
    <button aria-label="上一页" disabled={!page} onClick={() => move(start - pageSize)}><ArrowLeft /></button>
    <span>{position(page + 1)} / {position(pages)}</span>
    <button aria-label="下一页" disabled={page + 1 === pages} onClick={() => move(start + pageSize)}><ArrowRight /></button>
  </div>
  const choose = <button className="ps-primary" disabled={!!busy} onClick={() => load('choose')}><FolderOpen />选择文件夹</button>
  return <section className="picks" ref={root} aria-label="选片台">
    <div className="ps-title">
      <h1>选片台{session && <span>{position(items.length)}</span>}</h1>
      {session && <div className="ps-actions">
        <button disabled={!!busy || !items.length} onClick={exportList}><Download />导出选片</button>
        {choose}
      </div>}
    </div>
    {session && <div className="ps-session">
      <label className="ps-select"><span>场次</span>
        <select aria-label="切换场次" disabled={!!busy} value={session.id} onChange={e => load('open', e.target.value)}>
          {sessions.map(s => <option key={s.id} value={s.id}>{s.name} · {s.count} 张{ s.offline ? ' · 离线' : '' }　{ s.path }</option>)}
        </select>
        <b>{session.name}</b><ChevronDown />
      </label>
      <span className="ps-path" title={session.path}>{session.path}</span>
      <button disabled={!!busy} title="选择保留原有文件和子目录的新位置，仅更改场次索引" onClick={() => load('relocate', session.id)}><FolderSearch />重新定位</button>
      <button disabled={!!busy || session.unlinked} onClick={() => load('rescan', session.id)}><RefreshCw />重新扫描</button>
    </div>}
    {reference && <div className="ps-reference">
      <span>本场参考</span><b title={reference.title}>{reference.title} · {reference.author}</b>
      <button disabled={!!busy} onClick={() => onReference(reference.id)}>查看参考<ArrowRight/></button>
      <button disabled={!!busy} onClick={() => link(null)}>解除关联</button>
    </div>}
    {pending && <div className="ps-reference">
      <span>来自资料库</span><b>{pending.title} · {pending.author}</b>
      {!session ? <span>选择场次后可关联</span> : pending.id === reference?.id ? <span>已关联本场</span> :
        <button disabled={!!busy} onClick={() => link(pending)}>{reference ? '替换本场参考' : '关联本场'}</button>}
      <button disabled={!!busy} aria-label="取消待关联的参考" onClick={dismissPending}><X /></button>
    </div>}
    {error && <div className="ps-error" role="alert">{error}<button onClick={() => load('open', session?.id)}>重新读取</button></div>}
    {notice && <p className="ps-message" role="status">{notice}</p>}
    {session?.offline && <p className="ps-error">{session.unlinked
      ? '已恢复选片记录。请点「重新定位」选择此场次的原片文件夹。'
      : '原片文件夹离线。接入硬盘后重新扫描，若已更换盘符或目录，请点「重新定位」。'}</p>}
    {busy ? <p className="ps-empty" role="status">{busy}</p> : !session ?
      <div className="ps-intro">
        <h2>从一次拍摄开始</h2>
        <p>每个文件夹对应一个场次。读取 JPEG 和 PNG，保留原片。</p>
        {choose}
      </div> : <>
      <div className="ps-bar">
        <div className="ps-filters" role="group" aria-label="按选片状态筛选">
          {['全部', ...marks].map(m => <button key={m} aria-pressed={filter === m} onClick={() => { setFilter(m); setCursor(0) }}>
            {m}<span>{m === '全部' ? items.length : items.filter(p => p.mark === m).length}</span>
          </button>)}
        </div>{pagination}
      </div>
      <div className="ps-hints"><span>点击照片放大并写理由　← → 切换　0 未选　1 入选　2 备选　3 暂缓</span><SaveState /></div>
      {!current && !error && <div className="ps-empty">
        {items.length ? <>暂无「{filter}」的照片。<button onClick={() => setFilter('全部')}>查看全部</button></> :
          session.offline ? '当前场次没有可显示的记录。' : '文件夹内没有可预览的 JPEG 或 PNG 照片。'}
      </div>}
      <div className="ps-grid">
        {filtered.slice(start, start + pageSize).map((item, n) => <div key={item.id} className={index === start + n ? 'ps-active' : ''}>
          <button className="ps-thumbnail" aria-label={'放大 ' + item.path} onFocus={() => setCursor(start + n)} onClick={() => enlarge(start + n)}>
            {session.unlinked ? <span className="ps-unavailable">等待定位原片</span> :
              <Photo key={version} src={url(item, 'thumb')} path={item.path} />}
          </button>
          <div className="ps-caption">
            <button title={item.path + (item.reason ? '\n' + item.reason : '')} onClick={() => enlarge(start + n)}>
              <span><bdi dir="ltr">{item.path}</bdi></span>{item.reason && <MessageSquareText aria-label="已写理由" />}
            </button>
            <label className="ps-select" data-mark={item.mark}>
              <select aria-label={item.path + ' 的选片状态'} value={item.mark} onFocus={() => setCursor(start + n)}
                onChange={e => { edit(item, { mark: e.target.value }); e.target.blur() }}>
                {marks.map(m => <option key={m}>{m}</option>)}
              </select>{item.mark}<ChevronDown />
            </label>
          </div>
          {item.changed&&<button className="ps-check" onClick={()=>enlarge(start+n)}>文件变动 · 请复核原标记「{item.previousMark}」</button>}
        </div>)}
      </div>
      {pages > 1 && <div className="ps-bottom">{pagination}</div>}
    </>}
    {open && current && <dialog ref={dialog} className="ps-viewer" aria-label="查看大图"
      onCancel={e => { e.preventDefault(); close() }}>
      <div className="ps-toolbar">
        <button aria-label="上一张" disabled={index === 0} onClick={() => move(index - 1)}><ArrowLeft /></button>
        <span>{position(index + 1)} / {position(filtered.length)}</span>
        <button aria-label="下一张" disabled={index === filtered.length - 1} onClick={() => move(index + 1)}><ArrowRight /></button>
        <strong title={current.path}>{current.path}</strong>
        {reference && <button onClick={() => { close(); onReference(reference.id) }}>查看参考<ArrowRight/></button>}
        {!session?.offline && <button aria-pressed={actualSize} onClick={() => setActualSize(!actualSize)}>
          {actualSize ? <><Maximize />适应窗口</> : <><ZoomIn />原始大小</>}
        </button>}
        <button aria-label="关闭大图" title="关闭大图 (Esc)" onClick={close}><X /></button>
      </div>
      <div className={'ps-stage' + (actualSize ? ' ps-natural' : '')} key={current.id}>
        {session?.offline ? <span className="ps-unavailable">原片离线</span> : <Photo full path={current.path} src={url(current, 'full')} />}
      </div>
      <div className="ps-decide">
        <div className="ps-marks" role="group" aria-label="选片状态">
          {marks.map((m, n) => <button key={m} aria-pressed={current.mark === m} onClick={() => edit(current, { mark: m })}><kbd>{n}</kbd>{m}</button>)}
        </div>
        <textarea key={current.id} aria-label="选片理由" placeholder="写下取舍理由…" rows={2} value={current.reason}
          onChange={e => edit(current, { reason: e.target.value })} />
      </div>
      <div className="ps-hints"><span>{current.changed?'文件变动，重新标记前请核对。原选片为「'+current.previousMark+'」 '+(current.previousReason||''):'← → 切换照片　Esc 返回选片台'}</span><SaveState /></div>
    </dialog>}
  </section>
}
