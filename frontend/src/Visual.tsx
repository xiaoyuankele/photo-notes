import {useLayoutEffect,useEffect,useRef,useState} from 'react'
import {ArrowLeft,ArrowRight,Check,ChevronLeft,ChevronRight,Columns2,Expand,FolderPlus,GripVertical,Images,Minus,Plus,X} from 'lucide-react'
import {api,type Entry,images} from './api'

export type VisualActions={
  inspect:(id:string)=>void;addBoard:(r:Entry)=>void;
  pair:Entry[];select:(r:Entry)=>void
}
export function useModal(){
  const d=useRef<HTMLDialogElement>(null)
  useEffect(()=>{if(!d.current?.open)d.current?.showModal()},[])
  return d
}
export function WidthControl({size,resize}:{size:number;resize:(n:number)=>void}){
  return <label className="width-tool" title="调整缩略图尺寸"><Minus size={14}/><input type="range" aria-label="缩略图尺寸" min={160} max={380} step={20} value={size} onChange={e=>resize(+e.target.value)}/><Plus size={14}/></label>
}
export function Wall({rows,size,actions,move,remove,matched}:{rows:Entry[];size:number;actions:VisualActions;move?:(from:number,to:number)=>void;remove?:(id:string)=>void;matched?:string[]}){
  const box=useRef<HTMLDivElement>(null)
  useLayoutEffect(()=>{
    const root=box.current!
    // The card keeps its intrinsic height, even while images are decoding.
    // Reserve 4px rows in DOM order so small boards read from left to right.
    const observer=new ResizeObserver(entries=>{
      for(const item of entries){
        const cell=item.target as HTMLElement
        cell.style.gridRowEnd='span '+Math.max(1,Math.ceil((item.contentRect.height+24)/4))
      }
    })
    for(const el of root.children)observer.observe(el)
    return()=>observer.disconnect()
  },[rows.map(r=>r.id).join('/')])
  return <div className="masonry" ref={box} style={{gridTemplateColumns:'repeat(auto-fill, minmax('+size+'px, 1fr))'}}>
    {rows.map((r,i)=>{
      const keys=images(r),chosen=actions.pair.some(p=>p.id===r.id)
      return <article className="print" key={r.id} draggable={!!move}
        onDragStart={e=>{e.dataTransfer.setData('application/x-photo-notes-order',String(i))}}
        onDragOver={e=>{if(move&&e.dataTransfer.types.includes('application/x-photo-notes-order'))e.preventDefault()}}
        onDrop={e=>{const k=e.dataTransfer.getData('application/x-photo-notes-order');if(move&&k){e.preventDefault();move(+k,i)}}}>
        <button className="poster" onClick={()=>actions.inspect(r.id)}>
          {keys.length?<img src={'/covers/'+keys[0]} alt={r.title} loading="lazy" draggable={false}/>:
            <div className={'wordcover kind-'+r.type}><small>{r.type}　/　{r.date?.slice(0,4)||r.status||'手记'}</small>
              <strong>{r.title}</strong><p>{r.why||r.practice||r.note}</p></div>}
          {keys.length>1&&<span className="folio-count"><Images size={13}/>{keys.length}</span>}
        </button>
        <div className="caption"><button className="caption-text" title={r.title} onClick={()=>actions.inspect(r.id)}>
          {keys.length>0&&<b>{r.title}</b>}<span>{r.author}</span>
        </button><button className="icon" title="加入灵感板" aria-label={'分组 '+r.title} onClick={()=>actions.addBoard(r)}><FolderPlus/></button>
        <button className="icon" title={chosen?'取消对照':'加入对照'} aria-label={'对照 '+r.title} aria-pressed={chosen} onClick={()=>actions.select(r)}>{chosen?<Check/>:<Columns2/>}</button></div>
        {matched?.[i]&&<small className="byline">{matched[i]}</small>}
        {move&&<div className="sortline"><GripVertical size={14}/><span>{String(i+1).padStart(2,'0')}</span>
          <button title="前移" aria-label={'前移 '+r.title} disabled={i===0} onClick={()=>move(i,i-1)}><ArrowLeft size={15}/></button>
          <button title="后移" aria-label={'后移 '+r.title} disabled={i===rows.length-1} onClick={()=>move(i,i+1)}><ArrowRight size={15}/></button>
          <button onClick={()=>remove?.(r.id)}>移出本板</button></div>}
      </article>
    })}
  </div>
}

function Frames({r,initial=0,zoom}:{r:Entry;initial?:number;zoom?:(index:number)=>void}){
  const keys=images(r)
  const [n,go]=useState(initial)
  if(!keys.length)return null
  return <div className="frames">
    {zoom?<button className="photo-view" aria-label="放大参考图片" onClick={()=>zoom(n)}><img src={'/covers/'+keys[n]} alt={r.title}/><Expand size={18}/></button>:
      <div className="photo-view"><img src={'/covers/'+keys[n]} alt={r.title}/></div>}
    {keys.length>1&&<div className="frame-controls"><button aria-label="上一幅" onClick={()=>go((n+keys.length-1)%keys.length)}><ChevronLeft size={18}/></button>
       <span>{n+1} / {keys.length}</span><button aria-label="下一幅" onClick={()=>go((n+1)%keys.length)}><ChevronRight size={18}/></button>
       <div className="previews">{keys.map((k,i)=><button aria-label={'第 '+(i+1)+' 幅'} key={k} aria-pressed={i===n} onClick={()=>go(i)}><img alt="" src={'/covers/'+k}/></button>)}</div>
    </div>}
  </div>
}

function Lightbox({r,n,close}:{r:Entry;n:number;close:()=>void}){
  const dialog=useModal()
  return <dialog ref={dialog} className="photo-light" onCancel={close}>
    <div className="dialog-head"><b>{r.title}</b><button aria-label="关闭放大预览" onClick={close}><X/></button></div>
    <Frames r={r} initial={n}/>
  </dialog>
}
export function Gallery({row}:{row:Entry}){
  const [n,open]=useState(-1)
  return <><Frames r={row} zoom={open}/>{n>=0&&<Lightbox r={row} n={n} close={()=>open(-1)}/>}</>
}
export function Compare({pair,close}:{pair:Entry[];close:()=>void}){
  const d=useModal()
  const [swap,reverse]=useState(false)
  const [l,r]=swap?[pair[1],pair[0]]:pair
  return <dialog className="compare" ref={d} onCancel={close} aria-label="作品对照">
    <div className="dialog-head"><h2>作品对照</h2><button onClick={()=>reverse(!swap)}>交换左右</button><button className="icon" aria-label="关闭对照" onClick={close}><X/></button></div>
    <div className="diptych">{[l,r].map((v,i)=><section key={v.id}>
      <div className="plate"><span>{i?'B':'A'}</span>{v.author}　{v.date}</div><h3>{v.title}</h3>
      {images(v).length?<Frames r={v}/>:<div className="compare-note">{v.note||v.tags.join(' · ')||'仅有文字记录'}</div>}
      {v.why&&<p><b>我的笔记</b>{v.why}</p>}
      {v.practice&&<p><b>观察与试拍</b>{v.practice}</p>}
      {images(v).length>0&&v.note&&<p><b>记录与出处</b>{v.note}</p>}
      {v.url&&<button className="source-button" onClick={()=>api.source(v.id,false).catch(e=>alert(String(e)))}>打开原始出处 ↗</button>}
    </section>)}</div>
  </dialog>
}
