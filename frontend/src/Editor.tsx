import {useEffect, useId, useRef, useState} from 'react'
import {X, Check, ImagePlus, ArrowLeft, ArrowRight, Search} from 'lucide-react'
import {api,kinds,images,type Entry} from './api'
import {listenImages} from './attachments'

export function blank():Entry{
  return {id:'',type:'作品',title:'',author:'',tags:[],url:'',status:'待看',related:[],note:'',practice:'',why:''}
}
export function withSource(r:Entry,url:string){
  const next={...r,url}
  try{
    const u=new URL(url)
    const parts=u.pathname.split('/').filter(Boolean)
    if(u.hostname.toLowerCase()==='github.com'&&parts.length===2){
      const owner=parts[0],project=parts[1].replace(/\.git$/,'')
      if(owner&&project){
        next.url='https://github.com/'+owner+'/'+project
        next.title ||= project
        next.author ||= owner+'/'+project
        next.type='开源工具'
        if(next.status==='待看') next.status='候选工具'
      }
    }
  }catch{/* allow editing incomplete URLs */}
  return next
}

type Props={initial:Entry; all:Entry[];close:()=>void; save:(e:Entry)=>Promise<void>}
export default function Editor({initial,all,close,save}:Props){
  const [r,set]=useState(initial)
  const [tags,tag]=useState(initial.tags.join('，'))
  const [error,warn]=useState('')
  const [writing,pending]=useState(false)
  const [loading,progress]=useState(false)
  const busy=writing||loading
  const target='reference-drop-'+useId()
  const [query,search]=useState('')
  const [abandon,ask]=useState(false)
  const dlg=useRef<HTMLDialogElement>(null)
  const keys=images(r)
  const staged=useRef(new Set(initial.id?[]:images(initial)))
  function append(batch:string[]){
    if(!batch.length)return
    for(const key of batch)staged.current.add(key)
    set(prev=>{const imgs=[...images(prev),...batch];return {...prev,images:imgs,cover:imgs[0]}})
  }
  useEffect(()=>{
    dlg.current?.showModal()
    const stop=listenImages(target,append,warn,progress)
    return ()=>{stop();if(staged.current.size)void api.discard([...staged.current])}
  },[])
  const patch=(x:Partial<Entry>)=>set(v=>({...v,...x}))
  function requestClose(){
    if(busy)return
    if(!staged.current.size&&JSON.stringify(r)===JSON.stringify(initial)&&tags===initial.tags.join('，'))close()
    else ask(true)
  }
  async function cover(){
    pending(true);warn('')
    try{append(await api.pickImages())}catch(e){warn(String(e))}
    finally{pending(false)}
  }
  function arrange(n:number,to:number){
    const next=keys.slice()
    const [key]=next.splice(n,1)
    if(to>=0)next.splice(to,0,key)
    patch({images:next,cover:next[0]||''})
  }
  async function submit(){
    if(busy)return
    let result={...r,title:r.title.trim(),author:r.author.trim(),url:r.url.trim(),evidenceUrl:r.evidenceUrl?.trim(),
      tags:Array.from(new Set(tags.split(/[,，、\n]/).map(t=>t.trim()).filter(Boolean)))}
    if(!result.title||!result.author){warn('请填写题名和作者或平台');return}
    const by=all.filter(a=>a.type==='作者'&&a.title===result.author)
    if(result.type==='作品'&&initial.author!==result.author){
      const old=all.filter(a=>a.type==='作者'&&a.title===initial.author)
      result.related=result.related.filter(key=>!old.some(a=>a.id===key))
    }
    if(result.type==='作品'&&by.length===1&&!result.related.includes(by[0].id))result.related=[...result.related,by[0].id]
    if(result.type!=='开源工具'){delete result.license;delete result.platforms}
    pending(true);warn('')
    try{await save(result);close()}catch(e){warn(String(e))}finally{pending(false)}
  }
  const possible=all.filter(t=>t.id!==r.id&&!r.related.includes(t.id)&&
    [t.title,t.author,...t.tags].join(' ').toLowerCase().includes(query.trim().toLowerCase()))
  return <dialog ref={dlg} className="editor" id={target} data-file-drop-target={writing?undefined:''} aria-label="编辑资料" onCancel={e=>{e.preventDefault();requestClose()}}>
    <form onSubmit={e=>{e.preventDefault();void submit()}}>
      <div className="dialog-head"><h2>{r.id?'编辑资料':'收录资料'}</h2>
        <button type="button" className="icon" aria-label="关闭编辑" onClick={requestClose}><X/></button>
      </div>
      <div className="fields" inert={writing}>
        <div className="wide segmented">{kinds.map(k=><button type="button" key={k} aria-pressed={r.type===k}
          onClick={()=>patch({type:k,status:k==='开源工具'?'候选工具':k==='作者'?'关注':'待看'})}>{k}</button>)}</div>
        <label className="wide">原始链接<input value={r.url} placeholder="粘贴网页链接，GitHub 仓库可自动填写项目名"
          onChange={e=>patch({url:e.target.value})} onBlur={()=>set(withSource(r,r.url.trim()))}/></label>
        <label>{r.type==='作者'?'作者昵称':'题名'} *<input required value={r.title} onChange={e=>patch({title:e.target.value})}/></label>
        <label>{r.type==='作者'?'平台或个人主页名称':r.type==='开源工具'?'所属仓库':'作者或机构'} *<input required value={r.author}
          list={r.type==='作品'?'artists':undefined} onChange={e=>patch({author:e.target.value})}/></label>
        <datalist id="artists">{all.filter(a=>a.type==='作者').map(a=><option key={a.id} value={a.title}/>)}</datalist>
        <div className="wide attachment">
          <div className="filefield"><button type="button" onClick={cover} disabled={busy}><ImagePlus/>添加图片</button>
            <span>拖入 JPEG / PNG 或粘贴截图 · 首图作封面 · 仅保存预览</span></div>
          {keys.length>0&&<div className="tray">{keys.map((key,i)=><div key={key}>
            <img alt={'预览 '+(i+1)} src={'/covers/'+key}/>
            <div><button type="button" disabled={!i} onClick={()=>arrange(i,0)}>{i===0?'封面':'设封面'}</button>
            <button type="button" aria-label={'左移 '+(i+1)} disabled={!i} onClick={()=>arrange(i,i-1)}><ArrowLeft/></button>
            <button type="button" aria-label={'右移 '+(i+1)} disabled={i===keys.length-1} onClick={()=>arrange(i,i+1)}><ArrowRight/></button>
            <button type="button" aria-label={'移除 '+(i+1)} onClick={()=>arrange(i,-1)}><X/></button></div>
          </div>)}</div>}
        </div>
        <label className="wide">标签<input value={tags} onChange={e=>tag(e.target.value)} placeholder="例如 环境人像，视线，黄昏"/></label>
        <label>状态<input value={r.status||''} onChange={e=>patch({status:e.target.value})} list="states"/></label>
        <datalist id="states">{['关注','待看','已看','准备试拍','已试拍','候选工具','已试用'].map(x=><option key={x}>{x}</option>)}</datalist>
        <label>作品或发布日期<input value={r.date||''} placeholder="年份或年-月-日" onChange={e=>patch({date:e.target.value})}/></label>
        <label className="wide">记录与出处<textarea rows={3} value={r.note||''} onChange={e=>patch({note:e.target.value})}/></label>
        <label className="wide">{r.type==='开源工具'?'试用方法':'观察与试拍'}<textarea rows={2} value={r.practice||''} onChange={e=>patch({practice:e.target.value})}/></label>
        <label className="wide">我的笔记<textarea rows={2} value={r.why||''} onChange={e=>patch({why:e.target.value})}/></label>
        {r.type==='开源工具'&&<>
          <label>适用平台<input value={r.platforms||''} onChange={e=>patch({platforms:e.target.value})}/></label>
          <label>许可证<input value={r.license||''} onChange={e=>patch({license:e.target.value})}/></label>
        </>}
        <div className="wide relation-picker">
          <label>关联资料<div className="relation-search"><Search size={16}/><input value={query} placeholder="按姓名、题名、标签查找关联" onChange={e=>search(e.target.value)}/></div></label>
          <div>{r.related.map(id=><button className="chosen" key={id} type="button" onClick={()=>patch({related:r.related.filter(x=>x!==id)})}>{all.find(t=>t.id===id)?.title||id}<X size={13}/></button>)}</div>
          <div>{possible.slice(0,4).map(t=><button type="button" key={t.id} onClick={()=>{patch({related:[...r.related,t.id]});search('')}}>＋ {t.title}</button>)}</div>
        </div>
        <label className="wide">补充来源<input value={r.evidenceUrl||''} onChange={e=>patch({evidenceUrl:e.target.value})}/></label>
      </div>
      {abandon?<div className="dialog-foot"><span>放弃未保存的修改？</span>
        <button type="button" onClick={close}>放弃修改</button><button type="button" className="solid" onClick={()=>ask(false)}>继续编辑</button>
      </div>:<div className="dialog-foot"><span role="alert">{error}</span><button type="submit" disabled={busy} className="solid"><Check/>{busy?'处理中…':'保存资料'}</button></div>}
    </form>
  </dialog>
}
