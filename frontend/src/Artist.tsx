import {ArrowLeft,ArrowUpRight,PenLine,Plus} from 'lucide-react'
import {api,type Entry,images} from './api'
import {useState} from 'react'
import {Find} from './Shell'
import {Wall,WidthControl,type VisualActions} from './Visual'

export function worksOf(person:Entry,rows:Entry[]){
  const authors=rows.filter(a=>a.type==='作者')
  const names=authors.filter(a=>a.title===person.title)
  return rows.filter(r=>{
    if(r.type!=='作品')return false
    const credited=authors.filter(a=>r.related.includes(a.id)&&a.title===r.author)
    if(credited.length)return credited.some(a=>a.id===person.id)
    if(r.author===person.title)return names.length===1||r.related.includes(person.id)
    return r.related.includes(person.id)&&!authors.some(a=>a.title===r.author)
  })
}

type Props={person:Entry;rows:Entry[];actions:VisualActions;close:()=>void;edit:()=>void;create:()=>void;size:number;resize:(x:number)=>void}
export function Artist({person,rows,actions,close,edit,create,size,resize}:Props){
  const [q,search]=useState('')
  const works=worksOf(person,rows).filter(r=>[r.title,r.why,r.practice,...r.tags].join(' ').toLowerCase().includes(q.trim().toLowerCase()))
  const other=rows.filter(v=>v.type!=='作品'&&(v.related.includes(person.id)||person.related.includes(v.id)))
  return <section className="author-page">
    <div className="work-head"><button className="back" onClick={close}><ArrowLeft/>资料库</button><span className="divider">/</span><h1>摄影师</h1>
      <Find name="搜索作者作品" value={q} onChange={search} placeholder="搜索这位摄影师的作品"/>
      <button className="solid" onClick={create}><Plus/>收录该作者作品</button>
    </div>
    <div className="profile">
      {person.cover&&<button onClick={()=>actions.inspect(person.id)}><img alt={person.title} src={'/covers/'+person.cover}/></button>}
      <div>
        <div className="plate">{person.author}</div>
        <h1>{person.title}</h1>
        <p>{person.why||person.note}</p>
        <div className="inline">
          {person.url&&<button className="source-button" onClick={()=>api.source(person.id,false).catch(e=>alert(String(e)))}>打开作者主页<ArrowUpRight size={16}/></button>}
          <button onClick={()=>actions.inspect(person.id)}>作者档案</button>
          <button onClick={edit}><PenLine size={15}/>编辑</button>
        </div>
      </div>

    </div>
    <div className="board-tools"><h2>已收录作品 <em>{works.length}</em></h2>
      <span>{works.reduce((n,v)=>n+images(v).length,0)} 张本地预览</span><WidthControl size={size} resize={resize}/></div>
    {works.length?<Wall size={size} rows={works} actions={actions}/>:<p className="nothing">{q?'没有对应作品。':'还没有关联作品，可拖入图片或粘贴截图。'}</p>}
    {other.length>0&&<><h3>相关资料</h3>{other.map(v=><button key={v.id} className="related" onClick={()=>actions.inspect(v.id)}>{v.title}</button>)}</>}
  </section>
}
