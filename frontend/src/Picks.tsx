import { useEffect, useMemo, useRef, useState, useSyncExternalStore, type MouseEvent } from 'react'
import { ArrowLeft, ArrowRight, ChevronDown, Download, FolderOpen, FolderSearch, MessageSquareText, RefreshCw, X, Columns2, Pin, XCircle, SlidersHorizontal, ArrowUpDown, Folder, Folders, MoreHorizontal, ImageOff, Check, ImagePlus,Info, Images, Minus,Plus } from 'lucide-react'
import {Sidebar,Find,Popover,FilterSelect} from './Shell'
import Loupe from './Loupe'
import { api, type Session, type Item, type ScanState } from './api'
import PhotoCompare, { exposure, rawPreviewHint, Stars } from './PhotoCompare'
import { SelectionBar, useEditSelection } from './EditSelection'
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
      await api.review(id, mark, reason, item.stars)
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

function Photo({ src, item }: { src: string; item: Item }) {
  const [failed, setFailed] = useState(false)
  if (item.raw && (item.preview === 'none' || failed)) return <span className="ps-unavailable" title={rawPreviewHint(item)}>
    未能读取 RAW 预览<small>{item.companion ? '打开后可切换至配对 JPEG' : '请尝试重新扫描场次'}</small>
  </span>
  return failed ? <span className="ps-unavailable">无法预览，请检查文件</span> :
    <img src={src} loading="lazy" alt={item.path} draggable={false} onError={() => setFailed(true)} />
}

const byName = new Intl.Collator('zh-CN',{numeric:true,sensitivity:'base'})
const dateOf=(p:Item)=>p.captured?.slice(0,10)||'日期未知'
const displayable=(p:Item)=>!p.missing&&p.preview!=='none'&&p.preview!=='invalid'
type CompareSet={a:string;b:string;ids:string[]}
export default function Picks({ onReference,reportScan }: { onReference: (id: string) => void;reportScan:(label:string)=>void }) {
  const [sessions, setSessions] = useState<Session[]>([])
  const [session, setSession] = useState<Session>()
  const [reference, setReference] = useState<Reference | null>(null)
  const [pending, setPending] = useState(fromLibrary)
  const [items, setItems] = useState<Item[]>([])
  const [filter, setFilter] = useState('全部')
  const [cursor, setCursor] = useState(0)
  const [open, setOpen] = useState(false)
  const [initialEdit, setInitialEdit] = useState('')
  const [versions, setVersions] = useState<Awaited<ReturnType<typeof api.editIndex>>>({})
  const [editFilter, setEditFilter] = useState('全部状态')
  const [busy, setBusy] = useState('正在读取场次…')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [version, setVersion] = useState(0)
  const root = useRef<HTMLElement>(null)
  const viewport=useRef<HTMLDivElement>(null)
  const [scale,setScale]=useState(()=>Number(localStorage.getItem('photo.scale'))||192)
  const request = useRef(0)
  const moveFocus = useRef(false)
  const [cols,setCols]=useState(1)
  const grid=useRef<HTMLDivElement>(null)
  useEffect(()=>{
    const node=grid.current
    if(!node)return
    const update=()=>setCols(getComputedStyle(node).gridTemplateColumns.split(' ').length)
    const monitor=new ResizeObserver(update)
    monitor.observe(node)
    update()
    return()=>monitor.disconnect()
  },[session?.id,scale])
  const [date,setDate]=useState('')
  const [stars,setStars]=useState(0)
  const [kind,setKind]=useState('直出优先')
  const [sort,setSort]=useState('拍摄时间')
  const [query,setQuery]=useState('')
  const [details,annotate]=useState(()=>localStorage.getItem('photo.details')==='true')
  useEffect(()=>{localStorage.setItem('photo.scale',String(scale))},[scale])
  useEffect(()=>{localStorage.setItem('photo.details',String(details))},[details])
  useEffect(()=>{if(!notice)return;const t=setTimeout(()=>setNotice(''),4500);return()=>clearTimeout(t)},[notice])
  const [sessionQuery,filterSessions]=useState('')
  const [progress,setProgress]=useState<ScanState|null>(null)
  const [stopping,setStopping]=useState(false)
  const [loading,setLoading]=useState(0)
  const [pinned,pin]=useState('')
  const [compare,setCompare]=useState<CompareSet|null>(null)
  const [allSessions,across]=useState(false)
  const [editRevision, refreshEdits] = useState(0)
  useEffect(()=>{
    const refresh=()=>{if(!open)refreshEdits(n=>n+1)}
    window.addEventListener('focus',refresh)
    return ()=>window.removeEventListener('focus',refresh)
  },[open])
  useEffect(()=>{
    if(open||!session)return
    let active=true
    api.editIndex().then(index=>{if(active)setVersions(index||{})})
      .catch(e=>{if(active)setNotice('无法读取编辑状态 · '+message(e))})
    return ()=>{active=false}
  },[open,session?.id,version,editRevision])
  const itemMap=useMemo(()=>new Map(items.map(p=>[p.id,p])),[items])
  const sessionByItem=useRef(new Map<string,Session>())
  const owner=(p:Item)=>sessionByItem.current.get(p.id)
  const dates=useMemo(()=>Array.from(new Set(items.map(dateOf))).sort((a,b)=>a==='日期未知'?1:b==='日期未知'?-1:b.localeCompare(a)),[items])
  const results=useMemo(()=>{
    const words=query.toLowerCase().trim().split(/\s+/).filter(Boolean)
    return items.filter(p=>{
      if(date&&dateOf(p)!==date)return false
      if(stars===-1?p.stars>0:p.stars<stars)return false
      if(kind==='直出优先'&&p.raw&&p.companion&&p.mark==='未选'&&!p.stars&&!p.reason&&!p.changed&&!versions[p.id])return false
      if(kind==='RAW'&&!p.raw)return false
      if(kind==='JPEG'&&!/\.jpe?g$/i.test(p.path))return false
      if(kind==='未配对 RAW'&&(!p.raw||p.companion))return false
      if(kind==='缺失或无预览'&&displayable(p))return false
      if(editFilter==='有草稿'&&!versions[p.id]?.drafts)return false
      if(editFilter==='待更新'&&!versions[p.id]?.pending)return false
      if(editFilter==='有成片'&&!versions[p.id]?.results)return false
      if(words.length){
        const hay=[p.path,p.camera,p.lens,p.reason,p.focal,p.companion,p.captured,owner(p)?.name].join(' ').toLowerCase()
        if(!words.every(w=>hay.includes(w)))return false
      }
      return true
    }).sort((a,b)=>{
      if(sort==='星级优先'&&a.stars!==b.stars)return b.stars-a.stars
      if(sort==='拍摄时间'||sort==='最新在前'){
        if(Boolean(a.captured)!==Boolean(b.captured))return a.captured?-1:1
        if(a.captured!==b.captured)return (sort==='拍摄时间'?1:-1)*(a.captured>b.captured?1:-1)
      }
      return byName.compare(a.path,b.path)
    })
  },[items,query,stars,date,kind,sort,versions,editFilter])
  const filtered=useMemo(()=>filter==='全部'?results:results.filter(p=>p.mark===filter),[results,filter])
  const eligible=useMemo(()=>filtered.filter(p=>displayable(p)&&!owner(p)?.offline),[filtered])
  const [currentIndex,moveIndex]=useState<string>('')
  const reset=()=>{setEditFilter('全部状态');setDate('');setKind('直出优先');setStars(0);setQuery('');setFilter('全部');setSort('拍摄时间');setCursor(0);pin('')}
  const index = Math.max(0, Math.min(cursor, filtered.length - 1))
  const current = filtered[index]
  const batch = useEditSelection(filtered, owner, () => refreshEdits(n => n+1))
  const beforeClick = useRef<number|undefined>(undefined)
  function selectPhoto(e: MouseEvent, n: number, checkbox = false) {
    const fallback = beforeClick.current ?? index
    beforeClick.current = undefined
    if (checkbox || e.ctrlKey || e.metaKey || e.shiftKey) {
      batch.toggle(e, n, fallback)
      setCursor(n)
    } else {
      enlarge(n)
    }
  }
  const held=itemMap.get(pinned)
  const other=eligible.findIndex(v=>v.id===current?.id)
  const base=held||current
  const candidate=held&&current&&current.id!==held.id&&other>=0?current:eligible[other+1]||eligible[other-1]
  function compareWith(a?:Item,b?:Item){
    if(!a||!b||a.id===b.id||!displayable(a)||!displayable(b)||owner(a)?.offline||owner(b)?.offline)return
    if(open)setOpen(false)
    setCompare({a:a.id,b:b.id,ids:[a.id,...eligible.map(p=>p.id).filter(k=>k!==a.id)]})
  }
  const compareItems=useMemo(()=>compare?.ids.flatMap(id=>itemMap.get(id)??[])||[],[compare,itemMap])
  const page = Math.floor(index / pageSize)
  const pages = Math.ceil(filtered.length / pageSize)
  const start = page * pageSize
  useEffect(()=>{viewport.current?.scrollTo(0,0)},[page,filter,query,date,kind,stars,sort,editFilter,session?.id])
  const url = (p: Item, kind: 'thumb' | 'full') => '/media/' + encodeURIComponent(p.id) + '/' + kind + '?v=' + version
  useEffect(()=>{
    if(!open||!current||owner(current)?.offline)return
    const neighbor=filtered[index+1]
    if(!neighbor||owner(neighbor)?.offline||!displayable(neighbor))return
    const prefetch=new Image()
    prefetch.decoding='async'
    const t=window.setTimeout(()=>{prefetch.src=url(neighbor,'full')},80)
    return()=>window.clearTimeout(t)
  },[open,current?.id,version,filtered[index+1]?.id])

  useEffect(()=>{
    if(!currentIndex||loading)return
    const n=filtered.findIndex(x=>x.id===currentIndex)
    if(n>=0)setCursor(n)
    moveIndex('')
  },[currentIndex,loading,filtered])
  async function cancel(){
    if(!progress)return
    setStopping(true)
    try{await api.cancelScan(progress.token)}catch(e){setError(message(e));setStopping(false)}
  }
  async function load(action: 'open' | 'choose' | 'rescan' | 'relocate', id?: string) {
    const ticket = ++request.current
    setError('')
    setNotice('')
    setBusy(action === 'open' ? '正在读取场次…' : action === 'relocate' ? '正在核对原片位置…' : '正在读取文件夹…')
    try {
      await Promise.all(writes.values())
      if(failures.size)throw new Error('有未保存的记录，请先重试保存。')
      let fresh:Session|undefined
      if(action!=='open'){
        let job=await api.startScan(action,id||'')
        if(!job)return
        let wait=16
        while(job.running){
          setProgress(job)
          reportScan(job.total?Math.floor(job.done*100/job.total)+'%':'扫描中')
          await new Promise(resolve=>setTimeout(resolve,wait))
          wait=Math.min(150,wait*2)
          job=await api.scanState()
        }
        setProgress(null)
        if(job.cancelled){setNotice('已取消扫描，保留原索引和选片记录。');return}
        if(job.error)throw new Error(job.error)
        fresh=job.session
        setNotice((action==='relocate'?'已更新原片位置。':'扫描完成。')+'本次读取 '+job.updated+' 个文件，复用 '+job.reused+' 个已有索引。')
        // A fully unchanged rescan already has the latest rows and thumbnails.
        if(action==='rescan'&&fresh&&fresh.id===session?.id&&!session.offline&&
           job.updated===0&&job.reused===items.length&&items.every(p=>!p.missing))return
      }
      const list = (await api.sessions()) || []
      if (request.current !== ticket) return
      let last = ''
      try { last = localStorage.getItem(lastSession) || '' } catch { /* optional */ }
      const acrossAll=action==='open'&&(id==='*'||(!id&&last==='*'))
      const next = fresh || list.find(s => s.id === id) || list.find(s => s.id === last && s.count > 0)
        || list.find(s => s.count > 0) || list[0]
      const keepPosition=next&&next.id===session?.id&&acrossAll===allSessions
      if (!keepPosition) batch.clear()
      setSessions(list);setSession(next);across(acrossAll);setReference(null)
      setItems([]);pin('');setVersion(Date.now())
      if(!keepPosition)reset()
      if (!next) return
      const scope=acrossAll?list:[next]
      const goal=scope.reduce((n,s)=>n+s.count,0)
      const photos:Item[]=[]
      const owners=new Map<string,Session>()
      sessionByItem.current=owners
      let first=true
      for(const group of scope){
        for(let offset=0;offset<group.count;){
          const limit=first?128:800
          const batch=await api.photoPage(group.id,offset,limit)
          if(request.current!==ticket)return
          if(!batch?.length)break
          for(const p of batch){owners.set(p.id,group);photos.push(p)}
          offset+=batch.length
          if(first&&photos.length<goal){
            setItems([...photos]);setBusy('');first=false
          }
          if(photos.length<goal)setLoading(goal-photos.length)
        }
      }
      if (request.current !== ticket) return
      setLoading(0)
      setItems(photos)
      if(keepPosition&&current)moveIndex(current.id)
      try { localStorage.setItem(lastSession,acrossAll?'*':next.id) } catch { /* optional */ }
      if(!acrossAll){
        const linked=await api.getReference(next.id)
        if(request.current===ticket)setReference(linked)
      }
    } catch (e) {
      if (request.current === ticket) setError(message(e))
    } finally {
      if (request.current === ticket){setBusy('');setLoading(0);setProgress(null);reportScan('');setStopping(false)}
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

  function edit(item: Item, changes: Partial<Pick<Item, 'mark' | 'reason' | 'stars'>>) {
    if(loading||busy)return
    const latest=drafts.get(item.id)||itemMap.get(item.id)||item
    const updated = { ...latest, ...changes, changed:false }
    if(!compare&&sort==='星级优先')moveIndex(item.id)
    setItems(list => list.map(p => p.id === item.id ? updated : p))
    save(updated)
  }

  function move(to: number) {
    if (to < 0 || to >= filtered.length) return
    moveFocus.current = !open
    setCursor(to)
  }
  function enlarge(n: number, editID='') {
    setInitialEdit(editID)
    setCursor(n)
    setOpen(true)
  }
  function close() {
    setOpen(false)
    moveFocus.current = true
  }
  useEffect(() => {
    if(open&&!current)setOpen(false)
    if(!open&&moveFocus.current){
      moveFocus.current = false
      const el = root.current?.querySelector<HTMLButtonElement>('.ps-active .ps-thumbnail')
      el?.focus({ preventScroll: true })
      el?.scrollIntoView({ block: 'nearest' })
    }
  }, [open, current?.id, page,compare])

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (!current || busy || loading || compare || root.current?.querySelector('.popover-menu') || !root.current?.getClientRects().length || e.defaultPrevented ||
          document.querySelector('dialog[open]:not(.ps-viewer), [role="dialog"]:not(.ps-viewer), .shade') ||
          e.altKey || e.isComposing) return
      const target = e.target as HTMLElement
      if (target.closest('input, select, textarea, [contenteditable=true]')) return
      if(e.metaKey||e.ctrlKey) {
        if (open || e.shiftKey || e.key.toLowerCase()!=='a') return
        batch.all()
      } else if (!open && e.key==='Escape' && (batch.count||batch.result)) batch.clear()
      else if (!open && !e.shiftKey && e.key.toLowerCase()==='e') {
        if(!e.repeat)batch.begin(current)
      }
      else if(e.shiftKey&&/^Digit[0-5]$/.test(e.code)){edit(current,{stars:Number(e.code.slice(-1))})}
      else if(e.shiftKey)return
      else if (e.key === 'ArrowLeft') move(index - 1)
      else if (e.key === 'ArrowRight') move(index + 1)
      else if (!open && e.key === 'ArrowUp') move(index - cols)
      else if (!open && e.key === 'ArrowDown') move(index + cols)
      else if(e.key.toLowerCase()==='c'){if(!e.repeat)compareWith(base,candidate)}
      else if (/^[0-3]$/.test(e.key)) {
        if (!e.repeat) edit(current, { mark: marks[Number(e.key)] })
      } else if (e.key === ' ' && !e.repeat && (!target.closest('button') || target.closest('.ps-thumbnail,.ps-card-info'))) {
        if (open) close()
        else enlarge(index)
      } else return
      e.preventDefault()
    }
    window.addEventListener('keydown', key)
    return () => window.removeEventListener('keydown', key)
  })

  const disabled=!!busy||!!loading
  const canCompare=!!base&&!!candidate&&base.id!==candidate.id&&displayable(base)&&!owner(base)?.offline&&!disabled
  const extra=[date,stars,kind!=='直出优先',editFilter!=='全部状态'].filter(Boolean).length
  const pagination = pages > 1 && <div className="ps-pagination">
    <button aria-label="上一页" disabled={!page} onClick={() => move(start - pageSize)}><ArrowLeft /></button>
    <span>{position(page + 1)} / {position(pages)}</span>
    <button aria-label="下一页" disabled={page + 1 === pages} onClick={() => move(start + pageSize)}><ArrowRight /></button>
  </div>
  const choose=<button className="solid" onClick={()=>load('choose')} disabled={disabled}><FolderOpen/>选择文件夹</button>
  const allCount=sessions.reduce((n,v)=>n+v.count,0)
  const openScene=(id:string)=>{if(!disabled)void load('open',id)}
  function showPair(){
    const target=items.find(p=>owner(p)?.id===owner(current)?.id&&p.path===current.companion)
    if(target){reset();setKind('全部文件');moveIndex(target.id)}
  }
  return <section className="picks" ref={root} aria-label="选片台">
    <Sidebar target="picks">
      <div className="rail-caption"><h3>拍摄场次</h3><button title="添加拍摄文件夹" aria-label="添加拍摄文件夹" disabled={disabled} onClick={()=>load('choose')}><Plus/></button></div>
      {sessions.length>6&&<input className="scene-query" value={sessionQuery} onChange={e=>filterSessions(e.target.value)} placeholder="查找场次"/>}
      <button className="rail-item" aria-pressed={allSessions} disabled={disabled||!session} onClick={()=>openScene('*')}><Folders/><span>全部场次</span><small>{allCount}</small></button>
      {sessions.filter(s=>s.name.toLowerCase().includes(sessionQuery.toLowerCase())).map(s=><button className="rail-item" key={s.id} disabled={disabled} aria-pressed={!allSessions&&s.id===session?.id} title={s.path} onClick={()=>openScene(s.id)}>
        {s.offline?<ImageOff/>:<Folder/>}<span>{s.name}</span><small>{s.offline?'离线':s.count}</small>
      </button>)}
    </Sidebar>
    <div className="work-head">
      <label className="scene-title" title={allSessions?'全部场次':session?.path}>
        <h1>{session?(allSessions?'全部场次':session.name):'选片台'}</h1>
        {session&&<><ChevronDown/><select aria-label="切换场次" disabled={disabled} value={allSessions?'*':session.id} onChange={e=>openScene(e.target.value)}>
          <option value="*">全部场次 · 按日期查看</option>
          {sessions.map(s=><option key={s.id} value={s.id}>{s.name} · {s.count} 张{ s.offline?' · 离线':''}　{ s.path }</option>)}
        </select></>}
      </label>
      {session&&<>
        <Find placeholder="文件、相机、镜头或理由" name="搜索图库" value={query} onChange={q=>{setQuery(q);setCursor(0)}}/>
        {choose}
        {!allSessions&&<Popover label="场次操作" disabled={disabled} caption={<MoreHorizontal/>}>
          <small className="path">{session.path}</small>
          <button data-dismiss disabled={!!session.unlinked} onClick={()=>load('rescan',session.id)}><RefreshCw/>重新扫描</button>
          <button data-dismiss onClick={()=>load('relocate',session.id)}><FolderSearch/>重新定位</button>
          <button data-dismiss disabled={!items.length} onClick={exportList}><Download/>导出本场</button>
        </Popover>}
      </>}
    </div>
    {reference&&<div className="ps-reference">
      <span>本场参考</span><b title={reference.title}>{reference.title} · {reference.author}</b>
      <button disabled={disabled} onClick={()=>onReference(reference.id)}>查看参考<ArrowRight/></button>
      <button disabled={disabled} title="解除关联" aria-label="解除关联" onClick={()=>link(null)}><X/></button>
    </div>}
    {pending&&<div className="ps-reference">
      <span>来自资料库</span><b title={pending.title}>{pending.title} · {pending.author}</b>
      {!session||allSessions?<span>选择场次后可关联</span>:pending.id===reference?.id?<span>已关联本场</span>:
        <button disabled={disabled} onClick={()=>link(pending)}>{reference?'替换本场参考':'关联本场'}</button>}
      <button disabled={disabled} aria-label="取消待关联的参考" onClick={dismissPending}><X/></button>
    </div>}
    {error&&<div className="ps-error" role="alert">{error}<button onClick={()=>load('open',session?.id)}>重新读取</button></div>}
    {!allSessions&&session?.offline&&<div className="ps-error">{session.unlinked?'请重新定位原片文件夹，恢复后即可显示图片。':'原片目录离线，请接入硬盘再重新扫描。'}
      <button disabled={disabled} onClick={()=>load('relocate',session.id)}>重新定位</button></div>}
    {busy&&<div className="ps-center" role="status">
      {progress?<div className="ps-progress">
        <div><b>{progress.phase}</b><span>{progress.done}{progress.total>0?' / '+progress.total:''}</span>
        <button disabled={stopping} onClick={cancel}><XCircle/>{stopping?'正在取消…':'取消扫描'}</button></div>
        <progress value={progress.total?progress.done:undefined} max={progress.total||1}/>
        <p>已读取 {progress.updated} · 已复用 {progress.reused}　扫描期间可以切回资料库。</p>
      </div>:busy}
    </div>}
    {!session?!busy&&<div className="ps-center">
      <div className="empty-mark"><ImagePlus/></div>
      <h2>从一次拍摄开始</h2>
      <p>选择一个文件夹，按拍摄时间浏览照片。原片保留在原来的位置。</p>{choose}
      <small>JPEG　·　PNG　·　RAW 内嵌预览</small>
    </div>:<div className="ps-content" hidden={!!busy}>
      <div className="view-line">
        <div className="ps-filters" role="group" aria-label="按选片状态筛选">
          {['全部',...marks].map(m=><button key={m} aria-pressed={filter===m} onClick={()=>{setFilter(m);setCursor(0)}}>
            {m}<span>{m==='全部'?results.length:results.filter(p=>p.mark===m).length}</span>
          </button>)}
        </div>
        <div className="layout">
          <Popover label="筛选照片" active={extra>0} caption={<><SlidersHorizontal/>筛选{extra>0&&<b>{extra}</b>}</>}>
            <div className="filters-sheet">
              <FilterSelect title="拍摄日期" value={date||'全部拍摄日期'} choices={['全部拍摄日期',...dates]} select={v=>{setDate(v==='全部拍摄日期'?'':v);setCursor(0)}}/>
              <FilterSelect title="文件类型" value={kind} choices={['直出优先','全部文件','JPEG','RAW','未配对 RAW','缺失或无预览']} select={v=>{setKind(v);setCursor(0)}}/>
              <FilterSelect title="编辑状态" value={editFilter} choices={['全部状态','有草稿','待更新','有成片']} select={v=>{setEditFilter(v);setCursor(0)}}/>
              <FilterSelect title="星级" value={stars===-1?'未评级':stars===0?'全部星级':stars===5?'5 星':stars+' 星及以上'} choices={['全部星级','未评级','1 星及以上','2 星及以上','3 星及以上','4 星及以上','5 星']} select={v=>{setStars(v==='未评级'?-1:parseInt(v)||0);setCursor(0)}}/>
              <div><button onClick={reset}>重置</button><button className="solid" data-dismiss>显示 {filtered.length} 张</button></div>
            </div>
          </Popover>
          <Popover label="排序方式" caption={<><ArrowUpDown/><span>{sort}</span></>}>
            {['拍摄时间','最新在前','星级优先','文件名'].map(t=><button data-dismiss aria-pressed={sort===t} key={t} onClick={()=>{setSort(t);setCursor(0)}}>{t}</button>)}
          </Popover>
          <button className="control ps-duo-start" disabled={!canCompare} onClick={()=>compareWith(base,candidate)} title="按 C 对比相邻两张"><Columns2/>双图对照</button>
        </div>
      </div>
      {(extra>0||held||items.some(p=>!p.preview&&!p.missing))&&<div className="ps-selection">
        {held&&<button onClick={()=>pin('')}><Pin/>固定 {held.path}<X/></button>}
        {date&&<button onClick={()=>{setDate('');setCursor(0)}}>{date}<X/></button>}
        {kind!=='直出优先'&&<button onClick={()=>{setKind('直出优先');setCursor(0)}}>{kind}<X/></button>}
        {editFilter!=='全部状态'&&<button onClick={()=>{setEditFilter('全部状态');setCursor(0)}}>{editFilter}<X/></button>}
        {stars!==0&&<button onClick={()=>{setStars(0);setCursor(0)}}>{stars===-1?'未评级':stars+' 星及以上'}<X/></button>}
        {items.some(p=>!p.preview&&!p.missing)&&<span>旧场次可{allSessions?'逐场重新扫描补充参数。':<button onClick={()=>load('rescan',session.id)}>重新扫描以读取参数</button>}</span>}
      </div>}
      <div className="ps-scroll" ref={viewport}>
        {!current&&!error&&<div className="ps-center">
          <Images/><h2>{items.length?'没有匹配的照片':'还没有可用的照片'}</h2>
          {items.length?<button className="solid" onClick={reset}>清空筛选</button>:<p>请选择包含 JPEG、PNG 或 RAW 的拍摄文件夹。</p>}
        </div>}
        <div className="ps-grid" ref={grid} inert={!!loading} data-selecting={!!batch.count} style={{gridTemplateColumns:'repeat(auto-fill, minmax('+scale+'px, 1fr))'}}>
          {filtered.slice(start,start+pageSize).map((item,n)=>{
            const active=index===start+n
            const edits=versions[item.id]
            const settings=details?exposure(item):''
            const picked = batch.selected.has(item.id)
            return <div key={item.id} className={active?'ps-card ps-active':'ps-card'} data-selected={picked}
              onPointerDown={()=>{beforeClick.current=index}}>
              <div className="ps-mat">
                <button className="ps-thumbnail" title={item.path} aria-label={'放大 '+item.path} onFocus={()=>setCursor(start+n)} onClick={e=>selectPhoto(e,start+n)}>
                  {owner(item)?.unlinked?<span className="ps-unavailable">等待定位原片</span>:
                  item.missing?<span className="ps-unavailable">原片已缺失</span>:item.preview==='invalid'?<span className="ps-unavailable">无法解码此文件</span>:
                  <Photo key={version} src={url(item,'thumb')} item={item}/>}
                </button>
                <button className="ps-checkbox" role="checkbox" aria-checked={picked} aria-label={'选择 '+item.path}
                  title={picked?'取消选择':'选择照片，按 Shift 连选'} onClick={e=>selectPhoto(e,start+n,true)}>
                  {picked&&<Check/>}
                </button>
                {displayable(item)&&!owner(item)?.offline&&<button className="ps-pin" title={pinned===item.id?'取消固定':held?'与固定照片对照':'固定为对照左图'} aria-label={(held&&pinned!==item.id?'对照 ':'固定 ')+item.path} aria-pressed={pinned===item.id} onClick={()=>{
                  if(held&&pinned!==item.id){compareWith(held,item);return}
                  pin(pinned===item.id?'':item.id);setCursor(start+n)
                }}>{held&&pinned!==item.id?<Columns2/>:<Pin/>}</button>}
                {(item.raw||item.companion)&&<span title={item.companion} className="ps-pair">{item.raw?(item.preview==='embedded'?'RAW 预览':'RAW'):'JPEG + RAW'}</span>}
                {edits&&<button className="ps-edits" title="查看编辑版本" aria-label={'编辑版本 '+item.path}
                  onClick={()=>enlarge(start+n,item.id)}><span>{[edits.pending?'待更新 '+edits.pending:edits.results?'成片 '+edits.results:'',edits.drafts?'草稿 '+edits.drafts:''].filter(Boolean).join(' · ')}</span></button>}
              </div>
              <div className="ps-caption">
                <button title={item.path+(item.reason?' · '+item.reason:'')} onClick={e=>selectPhoto(e,start+n)}>
                  <span><bdi dir="ltr">{item.path.split('/').pop()}</bdi></span>{item.reason&&<MessageSquareText aria-label="已写理由"/>}
                </button>
                <label className="ps-select" data-mark={item.mark}>
                  <select aria-label={item.path+' 的选片状态'} value={item.mark} onFocus={()=>setCursor(start+n)} onChange={e=>{edit(item,{mark:e.target.value});e.target.blur()}}>
                  {marks.map(m=><option key={m}>{m}</option>)}</select>{item.mark==='入选'&&<Check/>}{item.mark}<ChevronDown/>
                </label>
              </div>
              <div className="ps-card-info"><Stars value={item.stars} onChange={stars=>{setCursor(start+n);edit(item,{stars})}}/><small title={item.captured}>{allSessions?owner(item)?.name:dateOf(item)}</small></div>
              {details&&<div className="ps-params" title={[owner(item)?.name,item.captured,item.camera,item.lens,settings].filter(Boolean).join(' · ')}>{settings||item.camera||'未读取到拍摄参数'}</div>}
              {item.changed&&<button className="ps-check" onClick={()=>enlarge(start+n)}>请复核原标记「{item.previousMark}」 {item.previousStars||0} 星</button>}
            </div>
          })}
        </div>
      </div>
      <SelectionBar batch={batch} current={current} total={filtered.length}/>
      <div className="ps-status">
        {notice?<button className="scan-result" role="status" title={notice} onClick={()=>setNotice('')}><span>{notice}</span><X/></button>:
        <span>{loading?'加载中 · 剩余 '+loading+' 条':filtered.length+' 张可见 · '+items.length+' 个文件'}</span>}
        {pagination}
        <div><button className="control" title="显示拍摄参数" aria-label="显示拍摄参数" aria-pressed={details} onClick={()=>annotate(!details)}><Info/></button>
        <label className="width-tool" title="缩略图尺寸"><Minus/><input type="range" aria-label="图库缩略图尺寸" value={scale} min={165} max={356} step={1} onChange={e=>setScale(+e.target.value)}/><Plus/></label>
        <SaveState/></div>
      </div>
    </div>}
    {notice&&!session&&<button className="toast" role="status" onClick={()=>setNotice('')}>{notice}<X/></button>}
    {open&&current&&<Loupe items={filtered} initialEdit={initialEdit} index={index} move={move} edit={edit} close={close} url={url} owner={owner} status={<SaveState/>}
      compare={canCompare?()=>compareWith(base,candidate):undefined}
      reference={reference?()=>{close();onReference(reference.id)}:undefined}
      companion={current.companion?showPair:undefined}/>}
    {compare&&compareItems.length>1&&<PhotoCompare left={itemMap.get(compare.a)!} right={itemMap.get(compare.b)!} items={compareItems} onEdit={edit} onClose={()=>{setCompare(null);moveFocus.current=true}} status={<SaveState/>}/>}
  </section>
}
