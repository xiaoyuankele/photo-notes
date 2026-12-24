import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { ArrowLeft, ArrowRight, Link2, Maximize, Minus, Pin, Plus, Star, X } from 'lucide-react'
import type { Item } from './api'
import './compare.css'

export function Stars({ value, onChange }: { value: number; onChange: (n: number) => void }) {
  return <span className="pc-stars" role="group" aria-label="星级">
    {[1, 2, 3, 4, 5].map(n =>
      <button type="button" key={n} aria-label={n + ' 星'} aria-pressed={n === value}
        data-lit={n <= value} title={n === value ? '清除星级' : n + ' 星'}
        onClick={e => { e.stopPropagation(); onChange(n === value ? 0 : n) }}>
        <Star aria-hidden="true" fill={n <= value ? 'currentColor' : 'none'} />
      </button>)}
  </span>
}

export function exposure(item: Item) {
  const iso = item.iso && !/^iso/i.test(item.iso) ? 'ISO ' + item.iso : item.iso
  return [item.focal, item.aperture, item.shutter, iso].filter(Boolean).join(' · ')
}

export function Exif({ item }: { item: Item }) {
  const settings = exposure(item)
  const details = [item.captured, item.camera, item.lens].filter(Boolean).join(' · ')
  const data = [settings, details].filter(Boolean).join(' · ')
  return <span className="pc-exif" title={data}>
    <span>{settings || details || '未读取到拍摄参数'}</span>
    {settings && details && <span>{details}</span>}
  </span>
}

export const rawPixelHint = '1:1 按机内 JPEG 预览的实际像素显示，RAW 原始分辨率可能更高'
export const rawPreviewHint = (item: Item) => item.companion
  ? '未能读取 RAW 内嵌预览，可查看配对 JPEG 或重新扫描场次'
  : '未能读取 RAW 内嵌预览，请在场次菜单中重新扫描'

type Props = {
  left: Item
  right: Item
  items: Item[]
  onClose: () => void
  onEdit: (item: Item, changes: Partial<Pick<Item, 'mark' | 'reason' | 'stars'>>) => void
  status?: ReactNode
}
type View = { x: number; y: number; pixel: boolean; zoom: number }
type Size = { w: number; h: number }
export const fit: View = { x: .5, y: .5, pixel: false, zoom: 1 }
const clamp = (n: number, lo: number, hi: number) => Math.min(Math.max(n, lo), hi)
const validZoom = (v: View, n: number) => clamp(n, v.pixel ? 1 / 32 : 1, v.pixel ? 8 : 32)
export const scaledView = (view: View, factor: number) => ({ ...view, zoom: validZoom(view, view.zoom * factor) })

// Share the point of interest in image coordinates, not a CSS translation.
// Each pane independently fits its aspect ratio and clamps at the image edge.
function placement(view: View, box: Size, natural: Size) {
  const dpr = window.devicePixelRatio || 1
  const ratio = view.zoom * (view.pixel ? 1 / dpr : Math.min(box.w / natural.w, box.h / natural.h))
  const width = natural.w * ratio
  const height = natural.h * ratio
  const start = (point: number, outer: number, inner: number) => {
    const offset = inner > outer ? clamp(outer / 2 - point * inner, outer - inner, 0) : (outer - inner) / 2
    return Math.round(offset * dpr) / dpr
  }
  return { width, height, left: start(view.x, box.w, width), top: start(view.y, box.h, height), ratio: ratio * dpr }
}

function stageMessage(item: Item) {
  if (item.missing) return '原片暂时不可用，请检查文件夹后重新扫描'
  if (item.preview === 'none' && item.raw) return rawPreviewHint(item)
  if (item.preview === 'invalid') return '无法解码，请检查原文件'
  return ''
}

type FrameProps = {
  item: Item
  version?: {src: string; label: string}
  view: View
  setView: React.Dispatch<React.SetStateAction<View>>
}

export function Frame({ item, version, view, setView }: FrameProps) {
  const root = useRef<HTMLDivElement>(null)
  const [box, setBox] = useState<Size>({ w: 0, h: 0 })
  const [natural, setNatural] = useState<Size>()
  const [failed, setFailed] = useState(false)
  const drag = useRef<{ id: number; x: number; y: number } | null>(null)
  const message = version ? (failed ? '无法读取成片，请检查版本文件' : '')
    : stageMessage(item) || (failed ? item.raw ? rawPreviewHint(item) : '无法显示大图，请检查原片位置和文件格式' : '')

  useLayoutEffect(() => {
    const el = root.current!
    const observer = new ResizeObserver(([entry]) => {
      setBox({ w: entry.contentRect.width, h: entry.contentRect.height })
    })
    observer.observe(el)
    return () => observer.disconnect()
  }, [])

  // Native non-passive listener prevents the WebView itself from zooming.
  useEffect(() => {
    const el = root.current!
    const wheel = (event: WheelEvent) => {
      event.preventDefault()
      if (!natural || !box.w || !box.h || !event.deltaY) return
      const rect = el.getBoundingClientRect()
      const px = event.clientX - rect.left, py = event.clientY - rect.top
      const delta = event.deltaY * (event.deltaMode === 0 ? 1 : 24)
      setView(prev => {
        const zoom = validZoom(prev, prev.zoom * Math.exp(-clamp(delta, -300, 300) * .002))
        if (zoom === prev.zoom) return prev
        const old = placement(prev, box, natural)
        const next = placement({ ...prev, zoom }, box, natural)
        const anchor = (p: number, start: number, before: number, after: number, outer: number) => {
          if (after <= outer) return .5
          const half = outer / (2 * after)
          return clamp((p - start) / before + (outer / 2 - p) / after, half, 1 - half)
        }
        return { ...prev, zoom,
          x: anchor(px, old.left, old.width, next.width, box.w),
          y: anchor(py, old.top, old.height, next.height, box.h) }
      })
    }
    el.addEventListener('wheel', wheel, { passive: false })
    return () => el.removeEventListener('wheel', wheel)
  }, [box, natural, setView])

  const pos = natural && box.w && box.h ? placement(view, box, natural) : null
  const movable = !!pos && (pos.width > box.w || pos.height > box.h)
  return <div className="pc-stage" ref={root} data-pan={movable}
    onDoubleClick={e => {
      if (!pos) return
      const rect = e.currentTarget.getBoundingClientRect()
      if (view.pixel && view.zoom === 1) setView(fit)
      else setView({ pixel: true, zoom: 1,
        x: clamp((e.clientX - rect.left - pos.left) / pos.width, 0, 1),
        y: clamp((e.clientY - rect.top - pos.top) / pos.height, 0, 1) })
    }}
    onPointerDown={e => {
      if (!pos || !movable || e.button !== 0) return
      e.currentTarget.setPointerCapture(e.pointerId)
      drag.current = { id: e.pointerId, x: e.clientX - pos.left, y: e.clientY - pos.top }
    }}
    onPointerMove={e => {
      const origin = drag.current
      if (!pos || !origin || origin.id !== e.pointerId) return
      const pan = (start: number, outer: number, inner: number) =>
        (outer / 2 - clamp(start, outer - inner, 0)) / inner
      setView({ ...view,
        x: pos.width > box.w ? pan(e.clientX - origin.x, box.w, pos.width) : view.x,
        y: pos.height > box.h ? pan(e.clientY - origin.y, box.h, pos.height) : view.y })
    }}
    onLostPointerCapture={() => { drag.current = null }}>
    {message ? <span>{message}</span> : <>
      {!pos && <span>读取图像…</span>}
      <img alt={version?.label ?? item.path} draggable={false} src={version?.src ?? '/media/' + encodeURIComponent(item.id) + '/full'}
        onError={() => setFailed(true)}
        onLoad={e => setNatural({ w: e.currentTarget.naturalWidth, h: e.currentTarget.naturalHeight })}
        style={pos ? { width: pos.width, height: pos.height, left: pos.left, top: pos.top } : { visibility: 'hidden' }} />
      {pos && <small>{item.raw && natural && `${version ? '显影成片' : 'RAW 内嵌预览'} · ${natural.w} × ${natural.h} · `}{Math.round(pos.ratio * 100)}%</small>}
    </>}
  </div>
}

export default function PhotoCompare({ left, right, items, onClose, onEdit, status }: Props) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [rightId, choose] = useState(right.id)
  const [view, setView] = useState(fit)
  const a = useMemo(() => items.find(p => p.id === left.id) || left, [items, left])
  const choices = useMemo(() => items.filter(p => p.id !== a.id), [items, a.id])
  const index = useMemo(() => choices.findIndex(p => p.id === rightId), [choices, rightId])
  const b = choices[index] || right
  const prev = choices[index - 1], next = choices[index + 1]
  function zoom(factor: number) {
    setView(v => scaledView(v, factor))
  }
  useLayoutEffect(() => { dialog.current?.showModal() }, [])
  // Reaching either end disables the clicked arrow and can move focus to
  // document.body. Keep arrow shortcuts working in that state too.
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (!dialog.current?.open || e.ctrlKey || e.metaKey || e.altKey || e.isComposing || e.defaultPrevented) return
      if (e.key === 'ArrowLeft') { if (prev) choose(prev.id) }
      else if (e.key === 'ArrowRight') { if (next) choose(next.id) }
      else if (e.key === '-' || e.key === '_') zoom(.8)
      else if (e.key === '+' || e.key === '=') zoom(1.25)
      else return
      e.preventDefault()
    }
    window.addEventListener('keydown', key)
    return () => window.removeEventListener('keydown', key)
  }, [prev, next])
  return <dialog className="pc-viewer" aria-label="双图对照" ref={dialog}
    onCancel={e => { e.preventDefault(); onClose() }}>
    <div className="pc-toolbar">
      <h2>双图对照</h2>
      <span><Link2 />同步缩放与平移</span>
      <button type="button" onClick={() => zoom(.8)} aria-label="缩小"><Minus /></button>
      <button type="button" onClick={() => zoom(1.25)} aria-label="放大"><Plus /></button>
      <button type="button" aria-pressed={view.pixel && view.zoom === 1}
        onClick={() => setView(v => ({ ...v, pixel: true, zoom: 1 }))} title={a.raw || b.raw ? rawPixelHint : '每个图像像素对应一个屏幕像素'}>1:1</button>
      <button type="button" aria-pressed={!view.pixel && view.zoom === 1}
        onClick={() => setView(fit)} title="复位缩放与位置"><Maximize />适应窗口</button>
      <button type="button" aria-label="关闭对照" title="返回选片台 (Esc)" onClick={onClose}><X /></button>
    </div>
    <div className="pc-panes">
      {[a, b].map((item, side) => <section className="pc-pane" key={side} aria-label={side ? 'B 候选片' : 'A 基准片'}>
        <div className="pc-head">
          <b>{side ? 'B' : 'A'}</b>
          <strong title={item.path}><bdi>{item.path}</bdi></strong>
          {side ? <>
            <button type="button" aria-label="上一张候选片" disabled={!prev} onClick={() => choose(prev.id)}><ArrowLeft /></button>
            <span>{index + 1} / {choices.length}</span>
            <button type="button" aria-label="下一张候选片" disabled={!next} onClick={() => choose(next.id)}><ArrowRight /></button>
          </> : <span><Pin />固定基准片</span>}
        </div>
        <Frame key={item.id} item={item} view={view} setView={setView} />
        <Exif item={item} />
        <div className="pc-decisions">
          <Stars value={item.stars} onChange={stars => onEdit(item, { stars })} />
          {['未选', '入选', '备选', '暂缓'].map(mark =>
            <button type="button" key={mark} aria-pressed={mark === item.mark}
              onClick={() => onEdit(item, { mark })}>{mark}</button>)}
        </div>
      </section>)}
    </div>
    <div className="pc-foot"><span>← → 切换右图　·　滚轮缩放，拖动画面　·　双击切换 1:1　·　Esc 返回</span>{status}</div>
  </dialog>
}
