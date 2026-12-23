import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { ArrowLeft, ArrowRight, ChevronDown, Download, FolderOpen, FolderSearch, Maximize, MessageSquareText, RefreshCw, X, ZoomIn } from 'lucide-react'
import { CalendarDays, Columns2, Pin, Search, XCircle, SlidersHorizontal } from 'lucide-react'
import { api, type Session, type Item, type ScanState } from './api'
import PhotoCompare, { Stars, Exif } from './PhotoCompare'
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

function Photo({ src, path, full = false }: { src: string; path: string; full?: boolean }) {
  const [failed, setFailed] = useState(false)
  return failed ? <span className="ps-unavailable">无法预览，请检查文件</span> :
    <img src={src} loading={full ? 'eager' : 'lazy'} alt={path} draggable={false} onError={() => setFailed(true)} />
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
  const [actualSize, setActualSize] = useState(false)
  const [busy, setBusy] = useState('正在读取场次…')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [version, setVersion] = useState(0)
  const root = useRef<HTMLElement>(null)
  const dialog = useRef<HTMLDialogElement>(null)
  const request = useRef(0)
  const moveFocus = useRef(false)
  const [date,setDate]=useState('')
  const [stars,setStars]=useState(0)
  const [kind,setKind]=useState('直出优先')
  const [sort,setSort]=useState('拍摄时间')
  const [query,setQuery]=useState('')
  const [scale,setScale]=useState(250)
  const [progress,setProgress]=useState<ScanState|null>(null)
  const [stopping,setStopping]=useState(false)
  const [loading,setLoading]=useState(0)
  const [pinned,pin]=useState('')
  const [compare,setCompare]=useState<CompareSet|null>(null)
  const [allSessions,across]=useState(false)
  const itemMap=useMemo(()=>new Map(items.map(p=>[p.id,p])),[items])
  const sessionByItem=useRef(new Map<string,Session>())
  const owner=(p:Item)=>sessionByItem.current.get(p.id)
  const dates=useMemo(()=>Array.from(new Set(items.map(dateOf))).sort((a,b)=>a==='日期未知'?1:b==='日期未知'?-1:b.localeCompare(a)),[items])
  const results=useMemo(()=>{
    const words=query.toLowerCase().trim().split(/\s+/).filter(Boolean)
    return items.filter(p=>{
      if(date&&dateOf(p)!==date)return false
      if(stars===-1?p.stars>0:p.stars<stars)return false
      if(kind==='直出优先'&&p.raw&&p.companion&&p.mark==='未选'&&!p.stars&&!p.reason&&!p.changed)return false
      if(kind==='RAW'&&!p.raw)return false
      if(kind==='JPEG'&&!/\.jpe?g$/i.test(p.path))return false
      if(kind==='未配对 RAW'&&(!p.raw||p.companion))return false
      if(kind==='缺失或无预览'&&displayable(p))return false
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
  },[items,query,stars,date,kind,sort])
  const filtered=useMemo(()=>filter==='全部'?results:results.filter(p=>p.mark===filter),[results,filter])
  const eligible=useMemo(()=>filtered.filter(p=>displayable(p)&&!owner(p)?.offline),[filtered])
  const [currentIndex,moveIndex]=useState<string>('')
  const reset=()=>{setDate('');setKind('直出优先');setStars(0);setQuery('');setFilter('全部');setSort('拍摄时间');setCursor(0);pin('')}
  const index = Math.max(0, Math.min(cursor, filtered.length - 1))
  const current = filtered[index]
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
      if (!current || busy || loading || compare || !root.current?.getClientRects().length || e.defaultPrevented ||
          document.querySelector('dialog[open]:not(.ps-viewer), [role="dialog"]:not(.ps-viewer), .shade') ||
          e.altKey || e.metaKey || e.ctrlKey || e.isComposing) return
      const target = e.target as HTMLElement
      if (target.closest('input, select, textarea, [contenteditable=true]')) return
      if(e.shiftKey&&/^Digit[0-5]$/.test(e.code)){edit(current,{stars:Number(e.code.slice(-1))})}
      else if(e.shiftKey)return
      else if (e.key === 'ArrowLeft') move(index - 1)
      else if (e.key === 'ArrowRight') move(index + 1)
      else if(e.key.toLowerCase()==='c'){if(!e.repeat)compareWith(base,candidate)}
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

  const disabled=!!busy||!!loading
  const canCompare=!!base&&!!candidate&&base.id!==candidate.id&&displayable(base)&&!owner(base)?.offline&&!disabled
  const summary=(p:Item)=>[p.focal,p.aperture,p.shutter,p.iso&&'ISO '+p.iso].filter(Boolean).join(' · ')
  const pagination = pages > 1 && <div className="ps-pagination">
    <button aria-label="上一页" disabled={!page} onClick={() => move(start - pageSize)}><ArrowLeft /></button>
    <span>{position(page + 1)} / {position(pages)}</span>
    <button aria-label="下一页" disabled={page + 1 === pages} onClick={() => move(start + pageSize)}><ArrowRight /></button>
  </div>
  const choose = <button className="ps-primary" disabled={disabled} onClick={() => load('choose')}><FolderOpen />选择文件夹</button>
  return <section className="picks" ref={root} aria-label="选片台">
    <div className="ps-title">
      <h1>选片台{session && <span>{position(results.length)}</span>}</h1>
      {session && <div className="ps-actions">
        {!allSessions&&<button disabled={disabled || !items.length} onClick={exportList}><Download />导出本场</button>}
        {choose}
      </div>}
    </div>
    {session && <div className="ps-session">
      <label className="ps-select"><span>场次</span>
        <select aria-label="切换场次" disabled={disabled} value={allSessions?"*":session.id} onChange={e => load('open', e.target.value)}>
          <option value="*">全部场次 · 按日期查看</option>
          {sessions.map(s => <option key={s.id} value={s.id}>{s.name} · {s.count} 张{ s.offline ? ' · 离线' : '' }　{ s.path }</option>)}
        </select>
        <b>{allSessions?'全部场次':session.name}</b><ChevronDown />
      </label>
      <span className="ps-path" title={allSessions?'':session.path}>{allSessions?sessions.length+' 个文件夹':session.path}</span>
      {!allSessions&&<>
      <button disabled={disabled} title="选择保留原有文件和子目录的新位置，仅更改场次索引" onClick={() => load('relocate', session.id)}><FolderSearch />重新定位</button>
      <button disabled={disabled || session.unlinked} onClick={() => load('rescan', session.id)}><RefreshCw />重新扫描</button></>}
    </div>}
    {reference && <div className="ps-reference">
      <span>本场参考</span><b title={reference.title}>{reference.title} · {reference.author}</b>
      <button disabled={!!busy} onClick={() => onReference(reference.id)}>查看参考<ArrowRight/></button>
      <button disabled={!!busy} onClick={() => link(null)}>解除关联</button>
    </div>}
    {pending && <div className="ps-reference">
      <span>来自资料库</span><b>{pending.title} · {pending.author}</b>
      {!session||allSessions ? <span>选择场次后可关联</span> : pending.id === reference?.id ? <span>已关联本场</span> :
        <button disabled={!!busy} onClick={() => link(pending)}>{reference ? '替换本场参考' : '关联本场'}</button>}
      <button disabled={!!busy} aria-label="取消待关联的参考" onClick={dismissPending}><X /></button>
    </div>}
    {error && <div className="ps-error" role="alert">{error}<button onClick={() => load('open', session?.id)}>重新读取</button></div>}
    {notice && <p className="ps-message" role="status">{notice}</p>}
    {!allSessions&&session?.offline && <p className="ps-error">{session.unlinked
      ? '已恢复选片记录。请点「重新定位」选择此场次的原片文件夹。'
      : '原片文件夹离线。接入硬盘后重新扫描，若已更换盘符或目录，请点「重新定位」。'}</p>}
    {busy&&progress&&<div className="ps-progress" role="status">
        <div><b>{progress.phase}</b><span>{progress.done}{progress.total>0?' / '+progress.total:''}</span>
        <button disabled={stopping} onClick={cancel}><XCircle/>{stopping?'正在取消…':'取消扫描'}</button></div>
        <progress value={progress.total?progress.done:undefined} max={progress.total||1}/>
        <p>已读取 {progress.updated} · 已复用 {progress.reused}　扫描期间可以切回资料库。</p>
      </div>}
    {busy&&!progress&&<p className="ps-empty" role="status">{busy}</p>}
    {!session ? !busy&&
      <div className="ps-intro">
        <h2>从一次拍摄开始</h2>
        <p>选择拍摄文件夹，按日期浏览直出 JPEG、PNG 和 RAW 内嵌预览。原片只读。</p>
        {choose}
      </div> : <div hidden={!!busy}>
      <div className="ps-tools">
        <label><CalendarDays/><select aria-label="按拍摄日期" value={date} onChange={e=>{setDate(e.target.value);setCursor(0)}}>
          <option value="">全部拍摄日期</option>{dates.map(d=><option key={d}>{d}</option>)}</select></label>
        <label><select aria-label="文件类型" value={kind} onChange={e=>{setKind(e.target.value);setCursor(0)}}>
          {['直出优先','全部文件','JPEG','RAW','未配对 RAW','缺失或无预览'].map(t=><option key={t}>{t}</option>)}</select></label>
        <label><select aria-label="按星级筛选" value={stars} onChange={e=>{setStars(+e.target.value);setCursor(0)}}>
          <option value="0">全部星级</option><option value="-1">未评级</option>{[1,2,3,4,5].map(v=><option key={v} value={v}>{v===5?'5 星':v+' 星及以上'}</option>)}</select></label>
        <label><SlidersHorizontal/><select aria-label="排序方式" value={sort} onChange={e=>{setSort(e.target.value);setCursor(0)}}>
          {['拍摄时间','最新在前','星级优先','文件名'].map(t=><option key={t}>{t}</option>)}</select></label>
        <label className="ps-search"><Search/><input type="search" value={query} onChange={e=>{setQuery(e.target.value);setCursor(0)}} placeholder="文件、相机、镜头或理由" aria-label="搜索图库"/></label>
        <button onClick={reset}>重置</button>
      </div>
      {items.some(p=>!p.preview&&!p.missing)&&<div className="ps-message">旧索引尚未读取拍摄信息。{allSessions?'切换到对应场次后请重新扫描。':'点「重新扫描」补充日期、参数和 RAW 配对。'}</div>}
      <div className="ps-bar">
        <div className="ps-filters" role="group" aria-label="按选片状态筛选">
          {['全部', ...marks].map(m => <button key={m} aria-pressed={filter === m} onClick={() => { setFilter(m); setCursor(0) }}>
            {m}<span>{m === '全部' ? results.length : results.filter(p => p.mark === m).length}</span>
          </button>)}
        </div>
        <div className="ps-duo">
          <label title="缩略图尺寸"><input type="range" aria-label="图库缩略图尺寸" value={scale} min={210} max={400} step={10} onChange={e=>setScale(+e.target.value)}/></label>
          <button className="ps-duo-start" disabled={!canCompare} onClick={()=>compareWith(base,candidate)} title="固定左侧基准，与相邻帧比较（C）"><Columns2/>双图对照</button>{pagination}
        </div>
      </div>
      <div className="ps-hints">
        <span>{loading?'正在加载其余 '+loading+' 条索引…':held?'左图已固定 · '+held.path:'点图放大　C 对照相邻帧　1 / 2 / 3 取舍　Shift + 1–5 评级'}{held&&<button onClick={()=>pin('')}>取消固定</button>}</span>
        <span>{filtered.length} 张可见 · {items.length} 个文件　<SaveState /></span>
      </div>
      {!current && !error && <div className="ps-empty">
        {items.length ? <>没有符合筛选的照片。<button onClick={reset}>清空筛选</button></> :
          session.offline ? '当前场次没有可显示的记录。' : '文件夹内没有可索引的照片。'}
      </div>}
      <div className="ps-grid" inert={!!loading} style={{gridTemplateColumns:"repeat(auto-fill, minmax("+scale+"px, 1fr))"}}>
        {filtered.slice(start, start + pageSize).map((item, n) => <div key={item.id} className={index === start + n ? 'ps-active' : ''}>
          <div className="ps-mat">
          <button className="ps-thumbnail" aria-label={'放大 ' + item.path} onFocus={() => setCursor(start + n)} onClick={() => enlarge(start + n)}>
            {owner(item)?.unlinked ? <span className="ps-unavailable">等待定位原片</span> :
              item.missing?<span className="ps-unavailable">原片已缺失</span>:item.preview==='none'?<span className="ps-unavailable">RAW · 无内嵌预览</span>:item.preview==='invalid'?<span className="ps-unavailable">无法解码此文件</span>:
              <Photo key={version} src={url(item, 'thumb')} path={item.path} />}
          </button>
          {displayable(item)&&!owner(item)?.offline&&<button className="ps-pin" title={pinned===item.id?'取消固定':held?'与固定照片对照':'固定为对照左图'} aria-label={(held&&pinned!==item.id?'对照 ':'固定 ')+item.path} aria-pressed={pinned===item.id} onClick={()=>{
            if(held&&pinned!==item.id){compareWith(held,item);return}
            pin(pinned===item.id?'':item.id);setCursor(start+n)
          }}>{held&&pinned!==item.id?<Columns2/>:<Pin/>}</button>}
          {(item.raw||item.companion)&&<span title={item.companion} className="ps-pair">{item.raw?(item.preview==='embedded'?'RAW 预览':'RAW'):'JPEG + RAW'}</span>}
          </div>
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
          <div className="ps-card-info"><Stars value={item.stars} onChange={stars=>edit(item,{stars})}/><small title={item.captured}>{dateOf(item)}</small></div>
          <div className="ps-params" title={[owner(item)?.name,item.camera,item.lens,summary(item)].filter(Boolean).join(' · ')}>{[allSessions?owner(item)?.name:'',summary(item)||item.camera].filter(Boolean).join(' · ')}</div>
          {item.changed&&<button className="ps-check" onClick={()=>enlarge(start+n)}>文件变动 · 请复核原标记「{item.previousMark}」 {item.previousStars||0} 星</button>}
        </div>)}
      </div>
      {pages > 1 && <div className="ps-bottom">{pagination}</div>}
    </div>}
    {open && current && <dialog ref={dialog} className="ps-viewer" aria-label="查看大图"
      onCancel={e => { e.preventDefault(); close() }}>
      <div className="ps-toolbar">
        <button aria-label="上一张" disabled={index === 0} onClick={() => move(index - 1)}><ArrowLeft /></button>
        <span>{position(index + 1)} / {position(filtered.length)}</span>
        <button aria-label="下一张" disabled={index === filtered.length - 1} onClick={() => move(index + 1)}><ArrowRight /></button>
        <strong title={current.path}>{current.path}</strong>
        {reference && <button onClick={() => { close(); onReference(reference.id) }}>查看参考<ArrowRight/></button>}
        {canCompare&&<button onClick={()=>compareWith(base,candidate)}><Columns2/>双图对照</button>}
        {!owner(current)?.offline && displayable(current)&&<button aria-pressed={actualSize} onClick={() => setActualSize(!actualSize)}>
          {actualSize ? <><Maximize />适应窗口</> : <><ZoomIn />原始大小</>}
        </button>}
        <button aria-label="关闭大图" title="关闭大图 (Esc)" onClick={close}><X /></button>
      </div>
      <div className={'ps-stage' + (actualSize ? ' ps-natural' : '')} key={current.id}>
        {owner(current)?.offline ? <span className="ps-unavailable">原片离线</span> : !displayable(current)?<span className="ps-unavailable">{current.missing?'原片已缺失':'此文件无可用预览'}</span>: <Photo full path={current.path} src={url(current, 'full')} />}
      </div>
      <div className="ps-exif-row"><Stars value={current.stars} onChange={stars=>edit(current,{stars})}/>
        <Exif item={current}/>
        {current.raw&&<span>{current.preview==='embedded'?'RAW 内嵌预览':'RAW'}</span>}
        {current.companion&&<button title={current.companion} onClick={()=>{const target=items.find(p=>owner(p)?.id===owner(current)?.id&&p.path===current.companion);if(target){reset();setKind('全部文件');moveIndex(target.id);setActualSize(false)}}}>查看配对{current.raw?' JPEG':' RAW'}</button>}
      </div>
      <div className="ps-decide">
        <div className="ps-marks" role="group" aria-label="选片状态">
          {marks.map((m, n) => <button key={m} aria-pressed={current.mark === m} onClick={() => edit(current, { mark: m })}><kbd>{n}</kbd>{m}</button>)}
        </div>
        <textarea key={current.id} aria-label="选片理由" placeholder="写下取舍理由…" rows={2} value={current.reason}
          onChange={e => edit(current, { reason: e.target.value })} />
      </div>
      <div className="ps-hints"><span>{current.changed?'原片变动，需复核「'+current.previousMark+'」 '+(current.previousStars||0)+' 星 '+(current.previousReason||''):'← → 切换照片　Esc 返回选片台'}</span><SaveState /></div>
    </dialog>}
    {compare&&compareItems.length>1&&<PhotoCompare left={itemMap.get(compare.a)!} right={itemMap.get(compare.b)!} items={compareItems} onEdit={edit} onClose={()=>setCompare(null)} status={<SaveState/>}/>}
  </section>
}
