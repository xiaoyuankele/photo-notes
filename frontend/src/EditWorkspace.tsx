import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import {
  ArrowLeft, Check, ChevronRight, Columns2, ExternalLink, FileImage, FolderOpen,
  ImageOff, Layers, LoaderCircle, Maximize, Minus, Plus, RefreshCw, ShieldCheck
} from 'lucide-react'
import { api, type EditState, type EditVersion, type Item } from './api'
import { fit, Frame, rawPixelHint, scaledView } from './PhotoCompare'
import './edit-workspace.css'

type Props = {
  item: Item
  unavailable: string
  companion?: () => void
  close: () => void
}

const time = (s: string) => {
  const date = new Date(s)
  return Number.isNaN(date.getTime()) ? '' : date.toLocaleString('zh-CN', {
    year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false
  })
}
const status = (v: EditVersion) => {
  if (v.archived && v.working) return '待更新'
  if (v.ready) return '成片'
  if (v.archived) return '成片缺失'
  return v.project ? '草稿' : '工程缺失'
}
const saveKeys = /Mac/.test(navigator.platform) ? '⌘S' : 'Ctrl+S'

export default function EditWorkspace({ item, unavailable, companion, close }: Props) {
  const dialog = useRef<HTMLDialogElement>(null)
  const list = useRef<HTMLDivElement>(null)
  const [state, setState] = useState<EditState>()
  const [id, select] = useState('')
  const [action, setAction] = useState('')
  const [error, setError] = useState('')
  const [compared, compare] = useState(false)
  const [view, setView] = useState(fit)
  const [justSaved, setJustSaved] = useState(false)
  const [historyNo, setHistoryNo] = useState(0)
  const [opened, setOpened] = useState('')
  const rw2 = item.raw && /\.rw2$/i.test(item.path)
  const supported = rw2 || (!item.raw && /\.(jpe?g|png)$/i.test(item.path))
  const current = state?.versions?.find(v => v.id === id)
  const previous = current?.history?.find(v => v.revision === historyNo)
  const shown = previous || current
  const draft = current && !current.archived
  const working = current && (draft || current.working || current.id === opened)
  const caption = current ? 'V' + current.number + (previous ? ' · 第 ' + previous.revision + ' 次收录' : '') : ''
  const noPreview = rw2 && !item.missing && item.preview === 'none' && unavailable.includes('预览')
  const blocked = current?.sourceMismatch ? '原片离线或内容已变，请核对来源' : unavailable
  const canCompare = !!shown?.ready && !blocked
  const canEdit = state?.available && (shown ? shown.project : (!unavailable || noPreview))
  const preview = current && shown?.ready ? {
    src: '/edits/' + encodeURIComponent(item.id) + '/' + encodeURIComponent(current.id) + '/full?revision=' + shown.revision,
    label: '成片 ' + caption
  } : undefined

  // Each instance is scoped to a single original. Changing photos discards
  // the whole instance, including its in-flight responses and selected version.
  function showVersion(next: string, revision = 0) {
    setHistoryNo(revision)
    select(next)
    compare(false)
    setView(fit)
    setError('')
    setJustSaved(false)
  }
  async function run(label: string, task: () => Promise<EditState | void>, kind: 'open'|'save'|'refresh' = 'open') {
    if (action) return
    setError('')
    setAction(label)
    try {
      const next = await task()
      if (next) {
        setState(next)
        showVersion(kind==='refresh' && next.versions.some(v=>v.id===id) ? id : next.active)
        if (kind==='save') setOpened('')
        else if (!next.openFailed && kind==='open') setOpened(next.active)
        setJustSaved(kind==='save')
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally { setAction('') }
  }
  const reload = () => run('正在检测 PhotoCraft…', () => api.editState(item.id),'refresh')
  function back() {
    if (action) return
    if (compared) compare(false)
    else close()
  }
  function zoom(factor: number) {
    setView(old => scaledView(old, factor))
  }
  useLayoutEffect(() => {
    dialog.current?.showModal()
    if (supported) void reload()
  }, [])
  useLayoutEffect(() => {
    list.current?.querySelector('button[aria-pressed=true]')?.scrollIntoView({ block: 'nearest' })
  }, [id, action])
  useEffect(() => {
    function key(e: KeyboardEvent) {
      if (!dialog.current?.open || e.isComposing || e.altKey || e.ctrlKey || e.metaKey || e.defaultPrevented) return
      if (e.key.toLowerCase() === 'c' && canCompare && !action && !e.repeat) compare(!compared)
      else if (e.key === '-' || e.key === '_') zoom(.8)
      else if (e.key === '+' || e.key === '=') zoom(1.25)
      else return
      e.preventDefault()
    }
    window.addEventListener('keydown', key)
    return () => window.removeEventListener('keydown', key)
  })

  const instructions = !supported && item.raw ? (companion
    ? '如需编辑，请切换至配对 JPEG。'
    : '暂不支持这种 RAW 的显影。可编辑独立的 JPEG、PNG 和松下 RW2。')
    : !supported ? '目前支持 JPEG、PNG 和松下 RW2。'
    : previous ? '历史收录只读。可从这份工程另建版本，保留当前 V' + current?.number + '。'
    : current && !current.project ? '找不到编辑工程，请检查版本文件夹。'
    : !current && unavailable && !noPreview ? ''
    : draft ? '在 PhotoCraft 按 ' + saveKeys + ' 保存，再回到这里收录成片。'
    : working ? '在 PhotoCraft 按 ' + saveKeys + ' 保存，再更新 ' + caption + '。上一次收录可在历史中查看。'
    : current ? (justSaved ? '已收录。' : '') + '继续编辑会沿用 ' + caption + ' 的图层和编号。另建版本会从已收录的工程开始。'
    : rw2 ? '从 RW2 副本显影为 16 位工程。画幅和色彩可能与机内预览不同，成片保存为 PNG。'
    : '用原片副本创建独立工程，保留原片。'
  const warning = [...new Set([
    preview && blocked, state?.message, current?.warning, id === state?.active && state?.warning
  ].filter(Boolean))].join('　')
  return <dialog ref={dialog} className="pc-viewer ev-work" aria-label="照片编辑"
    onCancel={e => { e.preventDefault(); back() }}>
    <div className="ev-toolbar">
      <button type="button" onClick={close} disabled={!!action} title="返回大图"><ArrowLeft/>返回大图</button>
      <strong title={item.path}><bdi>{item.path.split('/').pop()}</bdi></strong>
      {shown?.ready && <button type="button" title={blocked || '对照原片与成片 (C)'}
        disabled={!canCompare || !!action} aria-label="与原片对照" aria-pressed={compared}
        onClick={() => compare(!compared)}><Columns2/>{compared ? '退出对照' : '与原片对照'}</button>}
      <div className="ev-zoom">
        <button type="button" onClick={() => zoom(.8)} aria-label="缩小"><Minus/></button>
        <button type="button" onClick={() => zoom(1.25)} aria-label="放大"><Plus/></button>
        <button type="button" title={item.raw && (!preview || compared) ? rawPixelHint : '原始大小'} aria-pressed={view.pixel && view.zoom === 1}
          onClick={() => setView(v => ({ ...v, pixel: true, zoom: 1 }))}>1:1</button>
        <button type="button" aria-pressed={!view.pixel && view.zoom === 1} aria-label="适应窗口"
          title="适应窗口" onClick={() => setView(fit)}><Maximize/></button>
      </div>
    </div>
    <section className="ev-preview" aria-label="版本预览" data-compare={compared}>
      {(!preview || compared) && <div className="ev-pane">
        <div className="ev-label"><span>{item.raw ? 'RAW 机内预览' : '原片'}</span>
          {current && !preview && <small>{draft ? '在 PhotoCraft 中查看草稿' : '成片暂时不可用'}</small>}
        </div>
        {blocked ? <p><ImageOff/>{blocked}</p> : <Frame item={item} view={view} setView={setView}/>}
      </div>}
      {preview && <div className="ev-pane">
        <div className="ev-label"><span>{preview.label}</span>{compared && <small>同步缩放与平移</small>}</div>
        <Frame key={preview.src} item={item} version={preview} view={view} setView={setView}/>
      </div>}
    </section>
    <aside aria-label="版本管理" aria-busy={!!action}>
      <div className="ev-engine">
        <b>PhotoCraft</b>
        {state && <span data-ready={state.available}>{state.available ? '可用' : '不可用'}</span>}
        {supported && <button type="button" title="重新检测" aria-label="重新检测" onClick={reload} disabled={!!action}><RefreshCw/></button>}
      </div>
      <div className="ev-list" ref={list}>
        <button type="button" aria-label="原片" aria-pressed={!current} disabled={!!action} onClick={() => showVersion('')}>
          <FileImage/><span>原片</span><small><ShieldCheck/>只读</small>
        </button>
        {state?.versions?.map(v => <button type="button" key={v.id} aria-label={'版本 ' + v.number}
          aria-pressed={id === v.id} disabled={!!action} onClick={() => showVersion(v.id)}>
          <Layers/><span>V{v.number}<time>{time(v.finished || v.created)}</time></span>
          <small data-warning={!v.ready && (v.archived || !v.project)}>{status(v)}</small>
        </button>)}
      </div>
      <div className="ev-actions">
        {current && <div className="ev-folder">
          <span>V{current.number} · {previous ? '历史' : status(current)}</span>
          <button type="button" aria-label="打开文件夹" title="打开版本文件夹" disabled={!!action}
            onClick={() => run('正在打开文件夹…', () => api.openRevisionFolder(item.id, id, shown?.revision || 0))}><FolderOpen/>打开文件夹</button>
        </div>}
        {!!current?.history?.length && <label className="ev-history">收录历史
          <select aria-label="收录历史" value={historyNo} disabled={!!action}
            onChange={e=>showVersion(id,Number(e.target.value))}>
            <option value={0}>最新 · 第 {current.revision} 次收录</option>
            {current.history.map(h=><option key={h.revision} value={h.revision}>第 {h.revision} 次 · {time(h.finished)}{h.ready?'':'（成片缺失）'}</option>)}
          </select>
        </label>}
        {draft && current.number>1 && <small className="ev-raw-info">若从已有版本派生，首次保存前 PhotoCraft 标题可能沿用来源版本。请核对当前工程。</small>}
        {current?.rawWidth && <small className="ev-raw-info">RW2 显影 · {current.rawWidth} × {current.rawHeight} · 初始 16 位</small>}
        {!action && (error || warning) && <p className="ev-warning" role="alert">{error || warning}</p>}
        {action && <p role="status"><LoaderCircle/>{action}</p>}
        {!action && !error && instructions && (!supported || state?.available) && <p>{instructions}</p>}
        {supported && state && <>
          {current && !previous && <button type="button" className={working?'ev-secondary':'ev-primary'} disabled={!canEdit || !!action}
            onClick={() => run('正在打开工程…', () => api.resumeEdit(item.id, id))}><ExternalLink/>继续编辑 V{current.number}</button>}
          {current && !previous && <button type="button" className={working?'ev-primary':'ev-secondary'} disabled={!canEdit || !!action}
            onClick={() => run('正在生成成片…', () => draft ? api.finishEdit(item.id,id) : api.updateEdit(item.id,id,current.revision), 'save')}>
            <Check/>{draft ? '收录成片' : '更新 V'+current.number+' 成片'}</button>}
          {!draft && <button type="button" className={current && !previous ? 'ev-branch' : 'ev-primary'} disabled={!canEdit || !!action}
            onClick={() => run('正在创建工程…', () => previous ? api.forkRevision(item.id,id,previous.revision) : api.startEdit(item.id, id))}>
              <Plus/>{previous ? '从历史另建版本' : current ? '另建版本' : rw2 ? '显影并编辑 RW2' : '新建版本'}</button>}
        </>}
        {companion && !current && <button type="button" className="ev-secondary"
          onClick={() => { close(); companion() }}>切换至配对 JPEG<ChevronRight/></button>}
      </div>
    </aside>
  </dialog>
}
