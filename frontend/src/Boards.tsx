import {useState} from 'react'
import {Check,ChevronRight,Folder,FolderPlus,Layers,PenLine,Plus,Trash2,X} from 'lucide-react'
import {type Entry,type Board} from './api'
import {Sidebar,Find,Popover} from './Shell'
import {MoreHorizontal} from 'lucide-react'
import {Wall,WidthControl,useModal,type VisualActions} from './Visual'
export function trail(boards:Board[],b:Board){
  const names=[b.name]
  for(let p=boards.find(x=>x.id===b.parent);p&&names.length<=boards.length;p=boards.find(x=>x.id===p?.parent))names.unshift(p.name)
  return names.join('  /  ')
}
type Ops={boards:Board[];commit:(b:Board)=>Promise<Board>;drop:(id:string)=>Promise<void>}
const fresh=(parent=''):Board=>({name:'',parent,entries:[],id:''})

function BoardForm({boards,commit,drop,initial,close,done}:Ops&{initial:Board;close:()=>void;done:(b:Board|null)=>void}){
  const [b,change]=useState(initial)
  const [busy,lock]=useState(false),[error,warn]=useState('')
  const dlg=useModal()
  async function submit(del=false){
    lock(true)
    try{if(del){await drop(b.id);done(null)}else done(await commit(b))}
    catch(e){warn(String(e))}finally{lock(false)}
  }
  return <dialog ref={dlg} className="board-dlg" onCancel={e=>{e.preventDefault();if(!busy)close()}}>
    <form onSubmit={e=>{e.preventDefault();void submit()}}>
      <div className="dialog-head"><h2>{b.id?'管理灵感板':'新建灵感板'}</h2><button type="button" disabled={busy} className="icon" onClick={close}><X/></button></div>
      <div className="board-inputs"><label>名称<input autoFocus required placeholder="例如　街头人像" value={b.name} onChange={e=>change({...b,name:e.target.value})}/></label>
      <label>上级分组<select value={b.parent} onChange={e=>change({...b,parent:e.target.value})}><option value="">顶层</option>
      {boards.filter(x=>x.id!==b.id).map(x=><option key={x.id} value={x.id}>{trail(boards,x)}</option>)}</select></label>
      {error&&<p role="alert">{error}</p>}</div>
      <div className="dialog-foot"><div>{b.id&&<button type="button" disabled={busy||initial.entries.length>0||boards.some(a=>a.parent===b.id)} onClick={()=>{if(confirm('删除这个空灵感板？'))void submit(true)}}><Trash2 size={16}/>删除空板</button>}</div><button className="solid" disabled={busy}>保存灵感板</button></div>
    </form>
  </dialog>
}

export function Membership({boards,commit,entry,close}:Ops&{entry:Entry;close:()=>void}){
  const dlg=useModal()
  const [name,rename]=useState(''),[busy,lock]=useState(false),[error,warn]=useState('')
  const [parent,choose]=useState('')
  async function toggle(b:Board){
    lock(true);warn('')
    try{
      await commit({...b,entries:b.entries.includes(entry.id)?b.entries.filter(k=>k!==entry.id):[...b.entries,entry.id]})
      if(!b.id)rename('')
    }catch(e){warn(String(e))}finally{lock(false)}
  }
  return <dialog className="board-dlg" ref={dlg} onCancel={e=>{e.preventDefault();if(!busy)close()}}>
    <div className="dialog-head"><h2>加入灵感板</h2><button className="icon" disabled={busy} aria-label="关闭分组" onClick={close}><X/></button></div>
    <div className="board-inputs" inert={busy}>
      <b>{entry.title}</b>
      <div className="member-list">{boards.map(b=><button key={b.id} aria-pressed={b.entries.includes(entry.id)} disabled={busy} onClick={()=>toggle(b)}><Folder size={17}/>{trail(boards,b)}{b.entries.includes(entry.id)&&<Check size={17}/>}</button>)}</div>
      <form onSubmit={e=>{e.preventDefault();void toggle({...fresh(parent),name})}}>
        <label>新建并加入<input value={name} placeholder="灵感板名称" onChange={e=>rename(e.target.value)} required/></label>
        <select aria-label="新板上级分组" value={parent} onChange={e=>choose(e.target.value)}><option value="">顶层</option>
        {boards.map(b=><option key={b.id} value={b.id}>{trail(boards,b)}</option>)}</select>
        <button disabled={busy||!name.trim()} type="submit"><Plus size={17}/>创建并加入</button>
      </form>
      {error&&<p role="alert">{error}</p>}
    </div>
    <div className="dialog-foot"><small>点击分组即可保存或取消关联</small><button className="solid" onClick={close} disabled={busy}>完成</button></div>
  </dialog>
}

function ChooseEntries({entries,rows,close,submit}:{entries:string[];rows:Entry[];close:()=>void;submit:(ids:string[])=>Promise<Board>}){
  const dlg=useModal()
  const [ids,set]=useState(entries),[q,search]=useState(''),[error,warn]=useState(''),[busy,lock]=useState(false)
  return <dialog className="board-dlg" ref={dlg} onCancel={e=>{e.preventDefault();if(!busy)close()}}>
    <div className="dialog-head"><h2>从资料库挑选</h2><button className="icon" disabled={busy} onClick={close}><X/></button></div>
    <div className="board-inputs" inert={busy}>
      <input type="search" placeholder="搜索作者、题名或标签" value={q} onChange={e=>search(e.target.value)}/>
      <div className="member-list">{rows.filter(r=>[r.title,r.author,...r.tags].join(' ').toLowerCase().includes(q.trim().toLowerCase())).map(r=>
        <button key={r.id} aria-pressed={ids.includes(r.id)} onClick={()=>set(ids.includes(r.id)?ids.filter(id=>id!==r.id):[...ids,r.id])}>
          <span>{r.title}<small>{r.author}</small></span>{ids.includes(r.id)&&<Check size={18}/>}</button>)}</div>
      {error&&<p role="alert">{error}</p>}
    </div>
    <div className="dialog-foot"><small>已选 {ids.length} 条</small><button className="solid" disabled={busy} onClick={()=>{lock(true);submit(ids).then(close).catch(e=>{warn(String(e));lock(false)})}}>保存选择</button></div>
  </dialog>
}

type Props=Ops&{create:()=>void;rows:Entry[];actions:VisualActions;id:string;choose:(id:string)=>void;size:number;resize:(n:number)=>void}
export default function Boards({create,rows,actions,id,choose,size,resize,...ops}:Props){
  const {boards,commit}=ops
  const [q,search]=useState('')
  const select=(id:string)=>{search('');choose(id);warn('')}
  const [form,edit]=useState<Board|null>(null),[adding,show]=useState(false)
  const [busy,lock]=useState(false),[error,warn]=useState('')
  const b=boards.find(a=>a.id===id)??boards[0]
  const index=new Map(rows.map(r=>[r.id,r]))
  const selected=b?b.entries.flatMap(key=>index.get(key)??[]):[]
  const matching=selected.filter(r=>[r.title,r.author,...r.tags,r.why].join(' ').toLowerCase().includes(q.trim().toLowerCase()))
  const tree=(parent:string,level=0):React.ReactNode=>boards.filter(a=>a.parent===parent).map(a=>
    <div key={a.id}><button style={{paddingLeft:10+level*16}} aria-pressed={b?.id===a.id} onClick={()=>select(a.id)}>
      <Folder size={17}/><span>{a.name}</span><small>{a.entries.length}</small></button>{tree(a.id,level+1)}</div>)
  async function order(entries:string[]){
    if(busy)return
    lock(true);warn('')
    try{await commit({...b,entries})}catch(e){warn(String(e))}finally{lock(false)}
  }
  return <main className="board-space">
    <Sidebar target="boards"><div className="rail-caption"><h3>我的灵感板</h3><button aria-label="新建灵感板" title="新建灵感板" onClick={()=>edit(fresh())}><Plus/></button></div>
      <div className="hierarchy">{tree('')}</div>
      <button className="rail-item" onClick={()=>edit(fresh())}><FolderPlus/><span>新建灵感板</span></button></Sidebar>
    {!b?<div className="intro-board"><Layers size={40} strokeWidth={1.25}/><h2>把想一起看的作品放在一处</h2><p>按一次拍摄、一种光线或一个人物动作分组。同一件作品可以出现在多块板上。</p>
      <button className="solid" onClick={()=>edit(fresh())}>创建第一块灵感板<ChevronRight size={16}/></button></div>:
    <section className="board-main">
      <div className="work-head board-head">
        <label className="scene-title" title={trail(boards,b)}>
          <h1>{b.name}<em>{selected.length}</em></h1><ChevronRight className="down"/>
          <select aria-label="选择灵感板" value={b.id} onChange={e=>select(e.target.value)}>{boards.map(v=><option key={v.id} value={v.id}>{trail(boards,v)}</option>)}</select>
        </label>
        <Find name="搜索本板" placeholder="搜索本板作品、作者、标签" value={q} onChange={search}/>
        <button className="solid" onClick={()=>show(true)}><Plus/>挑选资料</button>
        <Popover label="灵感板操作" caption={<MoreHorizontal/>}>
          <button data-dismiss onClick={create}><Plus/>收录资料</button>
          <button data-dismiss onClick={()=>edit(fresh())}><FolderPlus/>新建灵感板</button>
          <button data-dismiss onClick={()=>edit(fresh(b.id))}><FolderPlus/>新建子板</button>
          <button data-dismiss onClick={()=>edit(b)}><PenLine/>管理灵感板</button>
        </Popover>
      </div>
      <div className="view-line"><span className="crumb" title={trail(boards,b)}>{b.parent?trail(boards,b):'灵感板'}</span>
        {q?<small>找到 {matching.length} 条</small>:<span className="muted-tip">{busy?'正在保存…':'拖动卡片调整顺序'}</span>}
        <WidthControl size={size} resize={resize}/></div>
      {boards.some(a=>a.parent===b.id)&&<div className="children">{boards.filter(a=>a.parent===b.id).map(a=><button key={a.id} onClick={()=>select(a.id)}><Folder size={16}/>{a.name} <small>{a.entries.length}</small></button>)}</div>}
      {error&&<p role="alert">{error}</p>}
      {!selected.length?<div className="nothing">这块板还没有作品。<button onClick={()=>show(true)}>从资料库挑选</button></div>:
      !matching.length?<div className="nothing">没有匹配的资料。<button onClick={()=>search('')}>清空搜索</button></div>:
      <Wall size={size} actions={actions} rows={matching}
        move={q?undefined:(from,to)=>{if(from===to||!b.entries[from])return;const copy=b.entries.slice();const [item]=copy.splice(from,1);copy.splice(to,0,item);void order(copy)}}
        remove={key=>void order(b.entries.filter(k=>k!==key))}/>}
    </section>}
    {form&&<BoardForm {...ops} initial={form} close={()=>edit(null)} done={saved=>{edit(null);select(saved?.id||form.parent)}}/>}
    {adding&&b&&<ChooseEntries entries={b.entries} rows={rows} close={()=>show(false)} submit={entries=>commit({...b,entries})}/>}
  </main>
}
