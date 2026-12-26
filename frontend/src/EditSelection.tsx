import { useEffect, useLayoutEffect, useMemo, useRef, useState, type MouseEvent } from 'react'
import { CollectDialog } from './CollectDialog'
import { CheckSquare, PencilLine, X } from 'lucide-react'
import { api, type Item, type Session } from './api'

// Keep temporary selection separate from the stored mark, rating and reason.
// Only submit IDs of visible, supported originals, never a RAW's companion.
export function supportsBatchEdit(item: Item) {
  return item.raw ? /\.rw2$/i.test(item.path) : /\.(jpe?g|png)$/i.test(item.path)
}

function editability(item: Item, owner?: Session) {
  if (owner?.offline || owner?.unlinked || item.missing) return '离线或缺失'
  if (!supportsBatchEdit(item)) return item.raw ? '不支持的 RAW' : '格式不支持'
  if (item.preview === 'invalid' && !item.raw) return '无法读取'
  if (item.changed) return '待复核'
  return ''
}

type Queue = {
  jobs: Item[]
  completed: number
  confirm?: boolean
  stopping?: boolean
}
type Result = { text: string; error?: boolean }
const groupSize = 8
const fileName = (item: Item) => item.path.split('/').pop()

export function useEditSelection(filtered: Item[], owner: (p:Item)=>Session|undefined, refresh: ()=>void) {
  const [selected, setSelected] = useState<Set<string>>(() => new Set())
  const [queue, setQueue] = useState<Queue>()
  const [result, setResult] = useState<Result>()
  const anchor = useRef('')
  const active = useRef(false)
  const stop = useRef(false)
  const selectedItems = useMemo(() => selected.size ? filtered.filter(p => selected.has(p.id)) : [], [filtered, selected])
  const jobs: Item[] = []
  const excluded = new Map<string,number>()
  for (const p of selectedItems) {
    const problem = editability(p, owner(p))
    if (!problem) jobs.push(p)
    else excluded.set(problem, (excluded.get(problem) || 0) + 1)
  }
  const skipped = Array.from(excluded, ([reason, n]) => reason + ' ' + n).join('、')
  const raw = jobs.some(p => p.raw)
  // Filtering drops hidden IDs permanently, even if the filter is later cleared.
  useLayoutEffect(() => {
    if (selected.size !== selectedItems.length) setSelected(new Set(selectedItems.map(p => p.id)))
    if (anchor.current && !filtered.some(p => p.id === anchor.current)) anchor.current = ''
  }, [filtered, selected.size, selectedItems])
  useEffect(() => () => { stop.current = true }, [])
  useEffect(() => {
    if (!result || result.error) return
    const timer = window.setTimeout(() => setResult(undefined), 6500)
    return () => window.clearTimeout(timer)
  }, [result])

  function clear() {
    anchor.current = ''
    setSelected(new Set())
    setResult(undefined)
  }
  function all() {
    setSelected(new Set(filtered.map(p => p.id)))
    setResult(undefined)
  }
  function toggle(e: MouseEvent, n: number, fallback: number) {
    if (queue) return
    const id = filtered[n].id
    const next = new Set(selected)
    if (e.shiftKey) {
      if (!e.ctrlKey && !e.metaKey) next.clear()
      const from = filtered.findIndex(p => p.id === anchor.current)
      const a = from < 0 ? (filtered[fallback] ? fallback : n) : from
      anchor.current = filtered[a].id
      for (let i = Math.min(a,n); i <= Math.max(a,n); i++) next.add(filtered[i].id)
    } else {
      anchor.current = id
      if (next.has(id)) next.delete(id)
      else next.add(id)
    }
    setSelected(next)
    setResult(undefined)
  }

  async function send(list: Item[]) {
    if (active.current || !list.length) return
    active.current = true
    stop.current = false
    const sent = new Set<string>()
    let warning = ''
    let error = ''
    try {
      for (const item of list) {
        if (stop.current) break
        setQueue({ jobs: list, completed: sent.size })
        const state = await api.editSelected(item.id)
        if (state.openFailed || !state.available) throw new Error(state.warning || state.message || 'PhotoCraft 未能打开工程')
        if (state.warning && !warning) warning = fileName(item) + ' · ' + state.warning
        sent.add(item.id)
      }
    } catch (e) {
      error = fileName(list[sent.size]) + ' · ' + (e instanceof Error ? e.message : String(e))
    } finally {
      active.current = false
      setQueue(undefined)
      // Failed and pending items stay selected. Retrying never resubmits a success.
      const remaining = (selectedItems.length ? jobs : list).filter(p => !sent.has(p.id))
      setSelected(new Set(remaining.map(p => p.id)))
      if (!remaining.length) anchor.current = ''
      const summary = ['已打开 ' + sent.size + ' 张', skipped && '已跳过 ' + skipped,
        stop.current && sent.size < list.length && '已取消剩余任务', error || warning].filter(Boolean)
      setResult({text: summary.join(' · '), error: !!error})
      refresh()
    }
  }
  function begin(current: Item) {
    if (queue || active.current) return
    setResult(undefined)
    if (!selectedItems.length) {
      const problem = editability(current, owner(current))
      if (problem) { setResult({ text: fileName(current) + ' · ' + problem + '，请打开大图核对', error:true }); return }
      if (current.raw) setSelected(new Set([current.id]))
      void send([current])
    } else if (jobs.length > groupSize) {
      setQueue({ jobs, completed: 0, confirm:true })
    } else {
      void send(jobs)
    }
  }
  function cancel() {
    if (queue?.confirm) setQueue(undefined)
    else {
      stop.current = true
      setQueue(q => q && {...q, stopping:true})
    }
  }
  return { selectedItems, owner, refresh, selected, count:selectedItems.length, jobs:jobs.length, skipped, raw, clear, all, toggle, begin, queue, cancel,
    send, result, dismiss:()=>setResult(undefined) }
}

type Selection = ReturnType<typeof useEditSelection>

function QueueDialog({queue, batch}: {queue: Queue; batch: Selection}) {
  const dialog = useRef<HTMLDialogElement>(null)
  useLayoutEffect(() => { dialog.current?.showModal() }, [])
  const { jobs, completed, confirm, stopping } = queue
  return <dialog ref={dialog} className="ps-batch-dialog" aria-label="打开所选照片"
    onCancel={e => { e.preventDefault(); batch.cancel() }}>
    {confirm ? <>
      <h2>在 PhotoCraft 中打开 {jobs.length} 张照片？</h2>
      <p>每张照片会打开一个工程。大量图层会占用较多内存，建议先打开 {groupSize} 张，其余照片保留勾选。</p>
      <div>
        <button className="control" onClick={batch.cancel}>取消</button>
        <button className="control" onClick={()=>batch.send(jobs)}>全部打开</button>
        <button className="solid" onClick={()=>batch.send(jobs.slice(0,groupSize))}>先打开 {groupSize} 张</button>
      </div>
    </> : <>
      <h2>正在打开 PhotoCraft <small>{completed+1} / {jobs.length}</small></h2>
      <progress value={completed} max={jobs.length}/>
      <p role="status">{stopping ? '当前照片处理完成后停止' : fileName(jobs[completed])}
        {jobs[completed].raw && !stopping && <><br/>RW2 按相机白平衡显影，色彩和画幅可能与直出不同</>}</p>
      <div><button className="control" disabled={stopping || completed+1===jobs.length} onClick={batch.cancel}>取消剩余</button></div>
    </>}
  </dialog>
}

export function SelectionBar({ batch, current, total }: { batch: Selection; current?: Item; total: number }) {
  const [collect, setCollect] = useState<Map<string,string>>()
  function preview() {
    const names = new Map<string,string>()
    const sessions = new Map<string,Set<string>>()
    for (const p of batch.selectedItems) {
      const s = batch.owner(p)
      if (!s) continue
      if (!sessions.has(s.name)) sessions.set(s.name,new Set())
      sessions.get(s.name)!.add(s.id)
    }
    for (const p of batch.selectedItems) {
      const s = batch.owner(p)
      const scene = s && (sessions.get(s.name)!.size>1 ? s.path || s.id : s.name)
      names.set(p.id,scene ? scene+' / '+p.path : p.path)
    }
    setCollect(names)
  }
  return <>
    {collect && <CollectDialog names={collect} close={()=>setCollect(undefined)} refresh={batch.refresh}/>}
    {batch.result && <div className="ps-batch-result" role={batch.result.error?'alert':'status'}>
      <span>{batch.result.text}</span>
      <button aria-label="关闭编辑提示" onClick={batch.dismiss}><X/></button>
    </div>}
    {!!batch.count && current && <div className="ps-batch" role="group" aria-label="批量编辑">
      <strong>已选择 {batch.count} 张</strong>
      <button className="control" disabled={batch.count===total} onClick={batch.all} title="全选所有页的筛选结果"><CheckSquare/>全选筛选结果</button>
      <button className="control" onClick={batch.clear}>取消选择</button>
      <span>
        {batch.skipped && <span>跳过 {batch.skipped}</span>}
        {batch.raw && <span>RW2 按相机白平衡显影，色彩和画幅可能与直出不同</span>}
        {!batch.skipped && !batch.raw && '优先继续已有工程'}
      </span>
      <button className="control" onClick={preview}>批量收录</button>
      <button className="solid" aria-label="编辑所选" disabled={!batch.jobs} title="在 PhotoCraft 中编辑所选照片 (E)" onClick={()=>batch.begin(current)}>
        <PencilLine/>编辑所选{batch.jobs!==batch.count && ' ('+batch.jobs+')'}
      </button>
    </div>}
    {batch.queue && <QueueDialog batch={batch} queue={batch.queue}/>}
  </>
}
