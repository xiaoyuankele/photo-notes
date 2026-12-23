import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import {
  ArrowLeftRight, BookOpen, ChevronLeft, ChevronRight, Columns2, Film,
  ImageOff, Maximize, MessageSquareText, PencilLine, X
} from 'lucide-react'
import type { Item, Session } from './api'
import { Exif, rawPixelHint, rawPreviewHint, Stars } from './PhotoCompare'
import EditWorkspace from './EditWorkspace'
import './loupe.css'

type Props = {
  initialEdit?:string
  items: Item[]
  index: number
  move: (index: number) => void
  close: () => void
  edit: (item: Item, changes: Partial<Pick<Item, 'mark' | 'reason' | 'stars'>>) => void
  compare?: () => void
  reference?: () => void
  companion?: () => void
  owner: (p: Item) => Session | undefined
  url: (p: Item, k: 'full' | 'thumb') => string
  status: ReactNode
}

type View = { x: number; y: number; scale: number }
type Size = { width: number; height: number }
const centered: View = { x: .5, y: .5, scale: 0 }
const clamp = (n: number, min: number, max: number) => Math.max(min, Math.min(max, n))
const marks = ['未选', '入选', '备选', '暂缓']
const stripKey = 'photo-notes.loupe.strip'
const fileName = (item: Item) => item.path.split('/').pop()
const count = (n: number) => String(n).padStart(2, '0')

// Scale is measured in physical pixels per image pixel. Zero means fit, so
// resizing or hiding the strip keeps the entire frame visible in fit mode.
function geometry(view: View, box: Size, image: Size) {
  const dpr = window.devicePixelRatio || 1
  const fit = Math.min(box.width / image.width, box.height / image.height) * dpr
  const scale = view.scale || fit
  const width = image.width * scale / dpr, height = image.height * scale / dpr
  const offset = (length: number, space: number, focus: number) => {
    const value = length < space ? (space - length) / 2 : clamp(space / 2 - length * focus, space - length, 0)
    return Math.round(value * dpr) / dpr
  }
  return { width, height, left: offset(width, box.width, view.x), top: offset(height, box.height, view.y), scale, fit }
}

function unavailable(item: Item, session?: Session) {
  if (session?.unlinked) return '请在选片台重新定位原片文件夹'
  if (session?.offline) return '原片离线，请连接硬盘'
  if (item.missing) return '未找到原片，请检查文件夹后重新扫描'
  if (item.preview === 'invalid') return '无法解码，请检查文件'
  if (item.raw && item.preview === 'none') return rawPreviewHint(item)
  return ''
}

function Thumb({ src }: { src: string }) {
  const [failed, fail] = useState(false)
  return !src || failed ? <ImageOff/> : <img alt="" src={src} draggable={false} onError={() => fail(true)}/>
}

// Mount only the frames close to the selection, even for very large shoots.
function Strip({ items, index, move, owner, url }: Pick<Props, 'items' | 'index' | 'move' | 'owner' | 'url'>) {
  const box = useRef<HTMLDivElement>(null)
  const [slots, setSlots] = useState(11)
  useLayoutEffect(() => {
    const observer = new ResizeObserver(([entry]) => {
      const n = Math.floor((entry.contentRect.width - 80) / 78)
      setSlots(clamp(n - (n % 2 === 0 ? 1 : 0), 5, 23))
    })
    observer.observe(box.current!)
    return () => observer.disconnect()
  }, [])
  const start = clamp(index - Math.floor(slots / 2), 0, Math.max(0, items.length - slots))
  const jump = Math.max(1, slots - 1)
  return <div className="lu-strip" ref={box} role="group" aria-label="附近照片">
    {items.length > slots && <button disabled={!start} aria-label="上一组照片" onClick={() => move(Math.max(0, index - jump))}><ChevronLeft/></button>}
    {items.slice(start, start + slots).map((item, i) => {
      const session = owner(item)
      const blocked = session?.unlinked || item.missing || item.preview === 'none' || item.preview === 'invalid'
      return <button className="lu-frame" key={item.id} onClick={() => move(start + i)}
        aria-current={index === start + i ? 'true' : undefined} aria-label={'切换至 ' + item.path}
        title={[item.path, item.mark, item.stars ? item.stars + ' 星' : ''].filter(Boolean).join(' · ')}>
        <Thumb src={blocked ? '' : url(item, 'thumb')}/>
        {item.mark !== '未选' && <i data-mark={item.mark}/>}
      </button>
    })}
    {items.length > slots && <button disabled={start + slots >= items.length} aria-label="下一组照片" onClick={() => move(Math.min(items.length - 1, index + jump))}><ChevronRight/></button>}
  </div>
}

export default function Loupe({ items, index, move, close, edit, compare, reference, companion, owner, url, status, initialEdit }: Props) {
  const item = items[index]
  const dialog = useRef<HTMLDialogElement>(null)
  const stage = useRef<HTMLDivElement>(null)
  const reason = useRef<HTMLTextAreaElement>(null)
  const drag = useRef<{ id: number; left: number; top: number } | undefined>(undefined)
  const [notes, showNotes] = useState(false)
  const [editing, setEditing] = useState('')
  const inEditor = editing === item.id
  const [strip, showStrip] = useState(() => {
    try { return localStorage.getItem(stripKey) !== '0' } catch { return true }
  })
  const [box, setBox] = useState<Size>({ width: 0, height: 0 })
  const [natural, setNatural] = useState<Size>()
  const [failed, fail] = useState(false)
  const [view, setView] = useState(centered)
  const failure = item.raw ? rawPreviewHint(item) : '无法读取图片，请核对原片位置和格式'
  const message = unavailable(item, owner(item)) || (failed ? failure : '')
  const pos = natural && box.width && box.height ? geometry(view, box, natural) : null
  const canPan = !!pos && (pos.width > box.width || pos.height > box.height)
  const pairText = item.raw ? '查看配对 JPEG' : '查看配对 RAW'

  useLayoutEffect(() => {
    const el = dialog.current!
    if (!el.open) el.showModal()
    el.focus({ preventScroll: true })
    // Show the editor only after its parent is in the dialog top layer.
    if (initialEdit === item.id) setEditing(item.id)
    const observer = new ResizeObserver(([entry]) => {
      const { width, height } = entry.contentRect
      setBox({ width, height })
    })
    observer.observe(stage.current!)
    return () => observer.disconnect()
  }, [])
  useLayoutEffect(() => {
    setView(centered)
    setNatural(undefined)
    drag.current = undefined
    fail(false)
    setEditing(prev=>prev===item.id?prev:'')
  }, [item.id])

  function toggleNotes() {
    if (notes) dialog.current?.focus({ preventScroll: true })
    showNotes(!notes)
  }
  useLayoutEffect(() => {
    if (notes) reason.current?.focus({ preventScroll: true })
  }, [notes])
  function toggleStrip() {
    try { localStorage.setItem(stripKey, strip ? '0' : '1') } catch { /* Preference is optional. */ }
    showStrip(!strip)
  }
  function zoom(factor: number, px = box.width / 2, py = box.height / 2) {
    if (!natural || !box.width || !box.height) return
    setView(prev => {
      const old = geometry(prev, box, natural)
      const scale = clamp(old.scale * factor, Math.min(old.fit, 1), Math.max(8, old.fit))
      const anchor = (p: number, start: number, length: number, space: number) =>
        length * scale <= space * old.scale ? .5 : clamp((p - start) / length + (space / 2 - p) * old.scale / (length * scale), 0, 1)
      return { x: anchor(px, old.left, old.width, box.width), y: anchor(py, old.top, old.height, box.height), scale }
    })
  }
  useEffect(() => {
    const el = stage.current!
    const wheel = (e: WheelEvent) => {
      e.preventDefault()
      const rect = el.getBoundingClientRect()
      const delta = e.deltaY * (e.deltaMode === 0 ? 1 : 24)
      if (delta) zoom(Math.exp(-clamp(delta, -300, 300) * .002), e.clientX - rect.left, e.clientY - rect.top)
    }
    el.addEventListener('wheel', wheel, { passive: false })
    return () => el.removeEventListener('wheel', wheel)
  }, [box, natural])

  useEffect(() => {
    function key(e: KeyboardEvent) {
      if (!dialog.current?.open || inEditor || e.isComposing || e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey ||
        (e.target as HTMLElement).closest('input, textarea, [contenteditable=true]')) return
      if (e.key.toLowerCase() === 'f' && !e.repeat) toggleStrip()
      else if (e.key.toLowerCase() === 'n' && !e.repeat) toggleNotes()
      else if (e.key === '=' || e.key === '+') zoom(1.25)
      else if (e.key === '-' || e.key === '_') zoom(.8)
      else return
      e.preventDefault()
    }
    window.addEventListener('keydown', key)
    return () => window.removeEventListener('keydown', key)
  })

  return <><dialog className="ps-viewer loupe" aria-label="查看大图" ref={dialog}
    onCancel={e => { e.preventDefault(); close() }}>
    <div className="ps-toolbar lu-top">
      <button aria-label="上一张" title="上一张 (←)" disabled={index === 0} onClick={() => move(index - 1)}><ChevronLeft/></button>
      <span className="lu-position">{count(index + 1)} / {count(items.length)}</span>
      <button aria-label="下一张" title="下一张 (→)" disabled={index === items.length - 1} onClick={() => move(index + 1)}><ChevronRight/></button>
      <strong title={item.path}><bdi>{fileName(item)}</bdi></strong>
      {companion && <button title={pairText + ' · ' + item.companion} onClick={companion}><ArrowLeftRight/>{pairText}</button>}
      {reference && <button onClick={reference}><BookOpen/>查看参考</button>}
      {compare && <button onClick={compare} title="双图对照 (C)"><Columns2/>双图对照</button>}
      <button className="lu-edit" onClick={() => setEditing(item.id)} title="管理 PhotoCraft 编辑版本"><PencilLine/>编辑照片</button>
      <div className="lu-zoom">
        {pos && <span title={natural?.width + ' × ' + natural?.height}>{Math.round(pos.scale * 100)}%</span>}
        <button title={item.raw ? rawPixelHint : '原始大小（双击）'} aria-label="原始大小" disabled={!pos} aria-pressed={view.scale === 1}
          onClick={() => setView({ ...centered, scale: 1 })}>1:1</button>
        <button title="适应窗口" aria-label="适应窗口" disabled={!pos} aria-pressed={view.scale === 0}
          onClick={() => setView(centered)}><Maximize/></button>
      </div>
      <button title="返回选片台 (Esc)" aria-label="关闭大图" onClick={close}><X/></button>
    </div>
    <div className="ps-stage lu-stage" ref={stage} data-pan={canPan}
      onDoubleClick={e => {
        if (!pos) return
        const rect = e.currentTarget.getBoundingClientRect()
        setView(view.scale === 1 ? centered : { scale: 1,
          x: clamp((e.clientX - rect.left - pos.left) / pos.width, 0, 1),
          y: clamp((e.clientY - rect.top - pos.top) / pos.height, 0, 1) })
      }}
      onPointerDown={e => {
        if (!pos || !canPan || e.button !== 0) return
        e.currentTarget.setPointerCapture(e.pointerId)
        drag.current = { id: e.pointerId, left: e.clientX - pos.left, top: e.clientY - pos.top }
      }}
      onPointerMove={e => {
        const start = drag.current
        if (!start || !pos || start.id !== e.pointerId) return
        const center = (offset: number, outer: number, inner: number) =>
          inner > outer ? (outer / 2 - clamp(offset, outer - inner, 0)) / inner : .5
        setView({ scale: pos.scale, x: center(e.clientX - start.left, box.width, pos.width), y: center(e.clientY - start.top, box.height, pos.height) })
      }}
      onLostPointerCapture={() => { drag.current = undefined }}>
      {message ? <p><ImageOff/>{message}</p> : <>
        {!pos && <p>读取图像…</p>}
        <img alt={item.path} key={item.id} draggable={false} src={url(item, 'full')}
          onError={() => fail(true)}
          onLoad={e => setNatural({ width: e.currentTarget.naturalWidth, height: e.currentTarget.naturalHeight })}
          style={pos ? { width: pos.width, height: pos.height, left: pos.left, top: pos.top } : { visibility: 'hidden' }}/>
      </>}
    </div>
    <div className="lu-bottom">
      {item.changed && <div className="lu-recheck">原片有变，请复核 · 原标记「{item.previousMark}」 · {item.previousStars || 0} 星　{item.previousReason}</div>}
      <div className="lu-controls">
        {item.raw && <small className="lu-source" title={natural && !message ? rawPixelHint : undefined}>
          {natural && !message ? <>RAW 内嵌预览<span>{natural.width} × {natural.height}</span></> : 'RAW'}
        </small>}
        <Exif item={item}/>
        <Stars value={item.stars} onChange={stars => edit(item, { stars })}/>
        <div className="ps-marks lu-marks" role="group" aria-label="选片状态">
          {marks.map((mark, i) => <button key={mark} title={mark + ' (' + i + ')'} aria-pressed={item.mark === mark}
            onClick={() => edit(item, { mark })}>{mark}</button>)}
        </div>
        <button title="选片理由 (N)" className="lu-reason" aria-expanded={notes}
          data-written={!!item.reason} onClick={toggleNotes}><MessageSquareText/>理由</button>
        <button aria-label="胶片条" title={strip ? '隐藏胶片条 (F)' : '显示胶片条 (F)'} aria-pressed={strip}
          onClick={toggleStrip}><Film/></button>
        <div className="lu-save">{status}</div>
      </div>
      {notes && <div className="lu-note">
        <textarea ref={reason} key={item.id} rows={2} value={item.reason} aria-label="选片理由"
          placeholder="写下这张照片的取舍理由…" onChange={e => edit(item, { reason: e.target.value })}
          onKeyDown={e => {
            if (!e.nativeEvent.isComposing && (e.key === 'Escape' || (e.key === 'Enter' && (e.ctrlKey || e.metaKey)))) {
              e.preventDefault(); e.stopPropagation(); toggleNotes()
            }
          }}/>
        <button onClick={toggleNotes} title="收起理由 (Esc)">收起</button>
      </div>}
      {strip && items.length > 1 && <Strip items={items} index={index} move={move} owner={owner} url={url}/>}
    </div>
  </dialog>
  {inEditor && <EditWorkspace key={item.id} item={item} unavailable={message}
    companion={item.raw ? companion : undefined} close={() => setEditing('')}/>}
  </>
}
