import {useEffect, useRef, useState} from 'react'
import {api, type CollectItem} from './api'
import {useModal} from './Visual'

const labels = {
  ready:'待收录', saved:'已收录', unchanged:'无变化', unsaved:'未保存',
  missing:'缺失', conflict:'来源或历史变动', failed:'失败', unsupported:'不支持'
}
const pending = (r:CollectItem) => r.status==='ready' || r.status==='failed'

export function CollectDialog({names, close, refresh}:{
  names:Map<string,string>; close:()=>void; refresh:()=>void
}) {
  const dialog = useModal()
  const [rows, update] = useState<CollectItem[]>([])
  const [phase, change] = useState<'loading'|'preview'|'running'|'done'>('loading')
  const [error, warn] = useState('')
  const [progress, track] = useState({done:0,total:0,name:''})
  const [stopping, stop] = useState(false)
  const attempted = useRef(new Set<CollectItem>())
  const active = useRef(false)
  const cancel = useRef(false)
  const [attempt, reload] = useState(0)
  useEffect(()=>{
    let disposed = false
    change('loading')
    warn('')
    api.planCollect([...names.keys()]).then(plan=>{
      if (disposed) return
      const seen = new Set<string>()
      for (const r of plan || []) {
        const key = JSON.stringify([r.itemId,r.versionId])
        if (!names.has(r.itemId) || (r.versionId && seen.has(key)) ||
          (r.status==='ready' && (!r.versionId || !Number.isInteger(r.revision) || r.revision<0)))
          throw new Error('收录清单与所选照片或版本不符，请重新预检')
        seen.add(key)
      }
      update(plan || [])
      change('preview')
    }).catch(e=>{if (!disposed) warn(String(e))})
    return ()=>{ disposed=true; cancel.current=true }
  }, [names,attempt])

  const running = phase==='running'
  const finished = phase==='done'
  const jobs = rows.filter(r=>r.status==='ready' || (finished && r.status==='failed' && attempted.current.has(r)))
  function exit() {
    if (!active.current) return close()
    cancel.current=true
    stop(true)
  }
  async function collect() {
    if (active.current || !jobs.length) return
    active.current=true
    cancel.current=false
    stop(false)
    change('running')
    let done=0
    try {
      for (const job of jobs) {
        if (cancel.current) break
        track({done,total:jobs.length,name:names.get(job.itemId)+' · V'+job.number})
        let result:CollectItem
        try {
          result=await api.collectOne(job.itemId,job.versionId,job.revision)
          if (result.itemId!==job.itemId || result.versionId!==job.versionId || result.status==='ready')
            throw new Error('返回结果与收录任务不符，请核对历史')
        } catch(e) {
          result={...job,status:'failed',message:String(e)}
        }
        if (result.status==='failed') {
          result={...job,status:'failed',message:result.message}
          attempted.current.add(result)
        } else if (!result.number) result={...result,number:job.number}
        done++
        update(list=>list.map(r=>r===job ? result : r))
      }
    } finally {
      active.current=false
      change('done')
      refresh()
    }
  }

  return <dialog ref={dialog} className="ps-batch-dialog ps-collect" aria-label="批量收录"
    onCancel={e=>{e.preventDefault();exit()}}>
    <h2>批量收录<small>已选 {names.size} 张</small></h2>
    {error ? <p role="alert">{error}</p> : phase==='loading' ? <p role="status">正在检查所选照片的编辑版本…</p> :
      running ? <>
        <progress value={progress.done} max={progress.total} aria-label="收录进度"/>
        <p role="status">{stopping?'当前版本完成后停止':'正在收录'} · {progress.done+1} / {progress.total}　{progress.name}</p>
      </> : finished ?
        <p role="status">已收录 {rows.filter(r=>r.status==='saved').length} 项 · 失败 {rows.filter(r=>r.status==='failed').length} 项 · 未执行 {rows.filter(r=>r.status==='ready').length} 项 · 跳过 {rows.filter(r=>!pending(r)&&r.status!=='saved').length} 项</p> :
        <p>将收录以下全部待收录版本，跳过其余项。仅使用已保存的工程，不改变原片、评级和标记。{!rows.length && '没有可收录的版本。'}</p>}
    {!!rows.length && <section aria-label="版本清单" tabIndex={0}>
      {rows.map((r,i)=><article key={i} data-status={r.status}>
        <strong>{names.get(r.itemId)}</strong>
        <span>{r.number ? 'V'+r.number+' · 已收录 '+r.revision+' 次' : '无版本'}</span>
        <b>{finished && r.status==='ready'?'未执行':labels[r.status] || '不可用'}</b>
        {r.message && <small>{r.message}{/会话已失效|PhotoCraft 已退出/.test(r.message) && '。这条提示不代表工程已丢失。'}</small>}
      </article>)}
    </section>}
    <div>
      {running ? <button className="control" disabled={stopping} onClick={exit}>取消剩余</button> : <>
        <button className="control" onClick={exit}>{finished?'完成':'取消'}</button>
        {error && <button className="solid" onClick={()=>reload(n=>n+1)}>重新预检</button>}
        {!!jobs.length && <button className="solid" onClick={collect}>{finished?'仅重试失败和未执行项':'确认收录'}（{jobs.length}）</button>}
      </>}
    </div>
  </dialog>
}
