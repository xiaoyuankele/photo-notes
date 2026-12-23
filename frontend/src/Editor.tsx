import {useEffect, useId, useRef, useState} from 'react'
import {X, Check, ImagePlus, ArrowLeft, ArrowRight, Search, ChevronDown, Link2, Trash2, Images} from 'lucide-react'
import {api,kinds,images,type Entry} from './api'
import {listenImages} from './attachments'
import './editor.css'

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
  const form=useRef<HTMLFormElement>(null)
  useEffect(()=>{
    function commit(e:KeyboardEvent){
      if(dlg.current?.open&&!e.isComposing&&(e.ctrlKey||e.metaKey)&&e.key==='Enter'&&!busy&&!abandon){
        e.preventDefault()
        form.current?.requestSubmit()
      }
    }
    window.addEventListener('keydown',commit)
    return()=>window.removeEventListener('keydown',commit)
  },[busy,abandon])
  const titleInput=useRef<HTMLInputElement>(null)
  const strip=useRef<HTMLDivElement>(null)
  const keys=images(r)
  const [selected,pick]=useState(keys[0]||'')
  const index=Math.max(0,keys.indexOf(selected))
  const current=keys[index]
  const staged=useRef(new Set(initial.id?[]:images(initial)))
  function append(batch:string[]){
    if(!batch.length)return
    for(const key of batch)staged.current.add(key)
    set(prev=>{const imgs=[...images(prev),...batch];return {...prev,images:imgs,cover:imgs[0]}})
    pick(batch[batch.length-1])
    warn('')
  }
  useEffect(()=>{
    dlg.current?.showModal()
    titleInput.current?.focus({preventScroll:true})
    const stop=listenImages(target,append,warn,progress)
    return ()=>{stop();if(staged.current.size)void api.discard([...staged.current])}
  },[])
  useEffect(()=>{
    strip.current?.children[index]?.scrollIntoView({block:'nearest',inline:'nearest'})
  },[index,current])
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
    pick(to>=0?key:next[Math.min(n,next.length-1)]||'')
    patch({images:next,cover:next[0]||''})
  }
  async function submit(){
    if(busy||abandon)return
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
  const tool=r.type==='开源工具'
  const artist=r.type==='作者'
  const authorLabel=artist?'平台或个人主页名称':tool?'所属仓库':'作者或机构'
  const possible=all.filter(t=>t.id!==r.id&&!r.related.includes(t.id)&&
    [t.title,t.author,...t.tags].join(' ').toLowerCase().includes(query.trim().toLowerCase()))
  const command=navigator.platform.startsWith('Mac')?'⌘':'Ctrl'
  return <dialog ref={dlg} className="editor" id={target} data-file-drop-target={busy||abandon?undefined:''}
    aria-label="编辑资料" onCancel={e=>{e.preventDefault();if(abandon)ask(false);else requestClose()}}>
    <form ref={form} onSubmit={e=>{e.preventDefault();void submit()}}>
      <div className="dialog-head">
        <h2>{r.id?'编辑资料':'收录资料'}</h2>
        <div className="segmented" role="group" aria-label="资料类型" inert={writing||abandon}>
          {kinds.map(k=><button type="button" key={k} aria-pressed={r.type===k}
            onClick={()=>{if(k!==r.type)patch({type:k,status:k==='开源工具'?'候选工具':k==='作者'?'关注':'待看'})}}>{k}</button>)}
        </div>
        <button type="button" className="icon" aria-label="关闭编辑" title="关闭 (Esc)" disabled={busy}
          onClick={()=>abandon?ask(false):requestClose()}><X/></button>
      </div>
      <div className="edit-body" inert={writing||abandon}>
        <section className="attachment" aria-label="参考图片">
          <div className="filefield">
            <strong>{artist?'作者图片':tool?'项目截图':'参考图片'}</strong>
            <span aria-live="polite">{loading?'正在生成预览…':current?(index+1)+' / '+keys.length:'可选'}</span>
            {current&&<button type="button" onClick={cover} disabled={busy}><ImagePlus/>添加图片</button>}
          </div>
          {current?<><div className="ed-stage"><img src={'/covers/'+current} alt={'当前图片 '+(index+1)}/></div>
            <div className="ed-order">
              <button type="button" disabled={index===0} onClick={()=>arrange(index,0)}>{index===0?'封面':'设封面'}</button>
              <button type="button" aria-label={'左移 '+(index+1)} title="向前移动" disabled={!index} onClick={()=>arrange(index,index-1)}><ArrowLeft/></button>
              <button type="button" aria-label={'右移 '+(index+1)} title="向后移动" disabled={index===keys.length-1} onClick={()=>arrange(index,index+1)}><ArrowRight/></button>
              <button type="button" aria-label={'移除 '+(index+1)} title="移除当前图片" onClick={()=>arrange(index,-1)}><Trash2/>移除</button>
            </div>
            <div className="tray" ref={strip} role="group" aria-label="选择图片">
              {keys.map((key,i)=><button type="button" key={key} aria-pressed={i===index}
                onClick={()=>pick(key)} title={i===0?'封面':'第 '+(i+1)+' 张'}>
                <img alt={'预览 '+(i+1)} src={'/covers/'+key} loading="lazy" draggable={false}/>
              </button>)}
            </div>
          </>:<button className="ed-drop" type="button" disabled={busy} onClick={cover}>
            <Images/><strong>添加图片</strong>
            <span>拖入 JPEG、PNG 或按 {command} + V 粘贴截图</span>
          </button>}
          <small>仅保存本地预览，原件保留在原处</small>
        </section>
        <div className="fields">
          <label>{artist?'作者昵称':'题名'} *<input ref={titleInput} required value={r.title}
            placeholder={artist?'摄影师或创作者':tool?'项目名称':r.type==='文献'?'书籍或文章标题':'作品或系列名称'} onChange={e=>patch({title:e.target.value})}/></label>
          <label>{authorLabel} *<input required value={r.author} placeholder={artist?'例如 哔哩哔哩':tool?'owner/repo':'输入或选择作者'}
            list={r.type==='作品'?'artists':undefined} onChange={e=>patch({author:e.target.value})}/></label>
          <datalist id="artists">{all.filter(a=>a.type==='作者').map(a=><option key={a.id} value={a.title}/>)}</datalist>
          <label className="wide">原始链接
            <div className="ed-url"><Link2/><input aria-label="原始链接" value={r.url} placeholder="粘贴网页链接，GitHub 仓库可自动填写项目名"
              onPaste={e=>{
                if(e.clipboardData.files.length)return
                const url=e.clipboardData.getData('text/plain').trim()
                const input=e.currentTarget
                if(input.selectionStart===0&&input.selectionEnd===input.value.length&&/^https?:\/\/github\.com\//i.test(url)){
                  e.preventDefault()
                  set(prev=>withSource(prev,url))
                }
              }}
              onChange={e=>patch({url:e.target.value})} onBlur={()=>set(v=>withSource(v,v.url.trim()))}/></div>
          </label>
          <label className="wide">标签<input value={tags} onChange={e=>tag(e.target.value)} placeholder={tool?'例如 归档，批处理':'例如 环境人像，视线，黄昏'}/></label>
          <label className="wide">我的笔记<textarea aria-label="我的笔记" rows={3} value={r.why||''} onChange={e=>patch({why:e.target.value})}
            placeholder={tool?'记录使用体验或适合的场景':'记下值得反复看的地方'}/></label>
          <details className="wide ed-section">
            <summary>详细信息<span>{[r.status,r.date].filter(Boolean).join(' · ')}</span><ChevronDown/></summary>
            <div className="ed-extra">
              <label>状态<input value={r.status||''} onChange={e=>patch({status:e.target.value})} list="states"/></label>
              <datalist id="states">{['关注','待看','已看','准备试拍','已试拍','候选工具','已试用'].map(x=><option key={x}>{x}</option>)}</datalist>
              <label>作品或发布日期<input value={r.date||''} placeholder="年份或年-月-日" onChange={e=>patch({date:e.target.value})}/></label>
              {tool&&<>
                <label>适用平台<input value={r.platforms||''} onChange={e=>patch({platforms:e.target.value})}/></label>
                <label>许可证<input value={r.license||''} onChange={e=>patch({license:e.target.value})}/></label>
              </>}
              <label className="wide">记录与出处<textarea aria-label="记录与出处" rows={2} value={r.note||''} onChange={e=>patch({note:e.target.value})}/></label>
              <label className="wide">{tool?'试用方法':'观察与试拍'}<textarea aria-label={tool?'试用方法':'观察与试拍'} rows={2} value={r.practice||''} onChange={e=>patch({practice:e.target.value})}/></label>
              <label className="wide">补充来源<input value={r.evidenceUrl||''} onChange={e=>patch({evidenceUrl:e.target.value})}/></label>
            </div>
          </details>
          <details className="wide ed-section">
            <summary>关联资料<span>{r.related.length? r.related.length+' 条':''}</span><ChevronDown/></summary>
            <div className="relation-picker">
              <div className="ed-url"><Search/><input aria-label="关联资料" value={query} placeholder="按姓名、题名、标签查找关联" onChange={e=>search(e.target.value)}
                onKeyDown={e=>{if(e.key==='Enter'&&!e.ctrlKey&&!e.metaKey)e.preventDefault()}}/></div>
              <div>{r.related.map(id=><button className="chosen" key={id} type="button" onClick={()=>patch({related:r.related.filter(x=>x!==id)})}>{all.find(t=>t.id===id)?.title||id}<X size={13}/></button>)}</div>
              <div>{possible.slice(0,6).map(t=><button type="button" key={t.id} onClick={()=>{patch({related:[...r.related,t.id]});search('')}}>＋ {t.title}</button>)}</div>
              {query&&!possible.length&&<small>没有待关联的匹配资料</small>}
            </div>
          </details>
        </div>
      </div>
      {abandon?<div key="confirm" className="dialog-foot"><span>放弃未保存的修改？</span>
        <button type="button" disabled={busy} onClick={close}>放弃修改</button><button type="button" className="solid" onClick={()=>ask(false)}>继续编辑</button>
      </div>:<div key="save" className="dialog-foot">
        {error?<span role="alert">{error}</span>:<small>{command} + Enter 保存</small>}
        <button type="button" onClick={requestClose} disabled={busy}>取消</button>
        <button type="submit" disabled={busy} className="solid"><Check/>{busy?'处理中…':'保存资料'}</button>
      </div>}
    </form>
  </dialog>
}
