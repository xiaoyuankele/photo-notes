import {useEffect,useMemo,useRef,useState} from 'react'
import {createRoot} from 'react-dom/client'
import {ArrowUpRight,Plus,X,Heart,Check,User,ChevronRight,PenLine,Grid2X2,List,Layers,Columns2,FolderPlus,Images,ArrowUpDown,ChevronDown} from 'lucide-react'
import {api,type Entry,type Board,images,kinds} from './api'
import Editor,{blank} from './Editor'
import Picks from './Picks'
import {Artist,worksOf} from './Artist'
import {DataDialog} from './DataDialog'
import Boards,{Membership} from './Boards'
import {Gallery,Compare,Wall,WidthControl,type VisualActions} from './Visual'
import {listenImages} from './attachments'
import './style.css'
import './library.css'
import {Rail,Find,Popover,sectionIcons,screens} from './Shell'
import './workspace.css'

const labels:Record<string,string>={id:'编号',title:'题名',author:'作者',type:'类型',status:'状态',date:'日期',tags:'标签',note:'资料记录',practice:'练习',why:'个人笔记',related:'关联编号',url:'链接',checked:'核对日',evidenceUrl:'补充来源',license:'许可',platforms:'平台',favorite:'收藏'}
type Props={actions:VisualActions;openArtist:(id:string)=>void;rows:Entry[];id:string;change:(id:string)=>void; save:(r:Entry)=>Promise<void>;edit:(r:Entry)=>void;useInShoot:(r:Entry)=>void}
function Inspector({actions,openArtist,rows,id,change,save,edit,useInShoot}:Props){
  const row=rows.find(r=>r.id===id)!
  const [text,note]=useState(row.why||'')
  const [state,status]=useState('')
  const [pending,setPending]=useState(false)
  const related=rows.filter(r=>(row.related.includes(r.id)||r.related.includes(row.id))&&
    (row.type!=='作者'||r.type!=='作品'||worksOf(row,rows).includes(r))&&
    (row.type!=='作品'||r.type!=='作者'||worksOf(r,rows).includes(row)))
  const artist=row.type==='作者'?row:rows.find(v=>v.type==='作者'&&worksOf(v,rows).some(work=>work.id===id))
  const isTool=row.type==='开源工具'
  async function put(favorite?:string,done?:()=>void){
    status('');setPending(true)
    try{await save({...row,why:text,favorite:favorite??row.favorite});status('已保存到本机');done?.()}
    catch(e){status(String(e))}finally{setPending(false)}
  }
  function leave(done:()=>void){
    if(pending)return
    if(text!==(row.why||''))void put(undefined,done)
    else done()
  }
  useEffect(()=>{
    const fn=(e:KeyboardEvent)=>{if(e.key==='Escape'&&!document.querySelector('dialog[open]'))leave(()=>change(''))}
    window.addEventListener('keydown',fn)
    return()=>window.removeEventListener('keydown',fn)
  })
  return <div className="shade" onMouseDown={e=>{if(e.target===e.currentTarget)leave(()=>change(''))}}>
    <aside className="inspector" role="dialog" aria-modal="true" aria-label="资料详情">
      <div className="drawer-top"><span>{[row.type,row.status].filter(Boolean).join('　/　')}</span>
        <div className="inline"><button onClick={()=>leave(()=>edit({...row,why:text}))}><PenLine/>编辑资料</button>
        <button className="icon" disabled={pending} onClick={()=>leave(()=>change(''))} aria-label="关闭详情"><X/></button></div></div>
      <div className="drawer-body">
        <Gallery row={row}/>
        <h2>{row.title}</h2>
        <div className="byline">{[row.author,row.date].filter(Boolean).join('　·　')}</div>
        <div className="inspect-tools">
          {artist&&<button onClick={()=>leave(()=>openArtist(artist.id))}><User/>摄影师主页</button>}
          <button onClick={()=>actions.addBoard(row)}><FolderPlus/>加入灵感板</button>
          <button aria-pressed={actions.pair.some(v=>v.id===row.id)} onClick={()=>leave(()=>{actions.select(row);change('')})}><Columns2/>{actions.pair.some(v=>v.id===row.id)?'移出对照':'加入对照'}</button>
        </div>
        <div className="inline tags">{row.tags.map(t=><span key={t}># {t}</span>)}</div>
        {(row.url||row.evidenceUrl)&&<div className="sources inline">{[row.url,row.evidenceUrl].map((url,i)=>url&&
           <button key={i} title={url} onClick={()=>api.source(row.id,!!i).catch(e=>status(String(e)))}>{i?'核对来源':'打开原始出处'}<ArrowUpRight/></button>)}</div>}
        {row.note&&<><h3>记录与出处</h3><p>{row.note}</p></>}
        {row.platforms&&<><h3>适用平台</h3><p>{row.platforms}</p></>}
        {row.license&&<><h3>许可</h3><p>{row.license}</p></>}
        {row.practice&&<><h3>{isTool?'试用方法':'观察与试拍'}</h3><p>{row.practice}</p></>}
        <div className="note-top"><h3>我的笔记</h3><button className="note-save" disabled={pending||text===(row.why||'')} onClick={()=>put()}><Check/>保存笔记</button></div>
        <textarea aria-label="我的笔记" placeholder={isTool?'记录试用结果和限制':'哪一帧让你停下来了？写下时间点和原因。'} rows={3} value={text}
          disabled={pending} onChange={e=>{note(e.target.value);status('')}}/>
        {related.length>0&&<><h3>关联资料</h3>{related.map(r=><button className="related" key={r.id} onClick={()=>leave(()=>change(r.id))}><span>{r.title}</span><ChevronRight/></button>)}</>}
        <div className="meta">编号 {row.id}{row.checked&&'　·　资料核对日 '+row.checked}</div>
      </div>
      {state&&<div role="status" className="saved">{state}</div>}
      <div className="drawer-foot">
        <button onClick={()=>put(row.favorite==='1'?'0':'1')} disabled={pending}><Heart fill={row.favorite==='1'?'#b44a0c':'none'} color="#b44a0c"/>{row.favorite==='1'?'移出收藏':'加入收藏'}</button>
        {!isTool&&<button className="solid" onClick={()=>leave(()=>useInShoot(row))} disabled={pending}>用作选片参考<ChevronRight/></button>}
      </div>
    </aside>
  </div>
}

function Studio(){
  const [rows,list]=useState<Entry[]>([])
  const [tab,toggle]=useState(()=>screens.find(t=>t===localStorage.getItem('photo.view'))||'选片台')
  const [small,fold]=useState(()=>localStorage.getItem('photo.rail')==='closed')
  const [order,sort]=useState('收录顺序')
  useEffect(()=>{localStorage.setItem('photo.rail',small?'closed':'open')},[small])
  useEffect(()=>{localStorage.setItem('photo.view',tab)},[tab])
  const [cat,filter]=useState('全部')
  const [q,search]=useState('')
  const [id,inspect]=useState('')
  const [form,editor]=useState<Entry|null>(null)
  const [busy,pending]=useState(false)
  const [message,notice]=useState('')
  const [fatal,error]=useState('')
  const [data,settings]=useState(false)
  const [dir,locate]=useState('')
  const [grid,showGrid]=useState(()=>localStorage.getItem("photo.grid")==="true")
  useEffect(()=>{localStorage.setItem("photo.grid",String(grid))},[grid])
  const [limit,more]=useState(80)
  const scroller=useRef<HTMLDivElement>(null)
  const picks=tab==='选片台',mood=tab==='灵感板'
  const [visited,visit]=useState(false)
  const [scanLabel,reportScan]=useState('')
  useEffect(()=>{if(picks)visit(true)},[picks])
  const [boards,setBoards]=useState<Board[]>([])
  const [boardId,chooseBoard]=useState('')
  const [artistId,chooseArtist]=useState('')
  const [membership,assign]=useState<Entry|null>(null)
  const [selected,select]=useState<string[]>([])
  const [comparing,compare]=useState(false)
  const [size,resize]=useState(()=>Number(localStorage.getItem('darkroom.tileSize'))||260)
  useEffect(()=>{localStorage.setItem('darkroom.tileSize',String(size))},[size])
  const person=rows.find(r=>r.id===artistId&&r.type==='作者')
  const dropId=useMemo(()=>'library-drop-'+Math.random().toString(36).slice(2),[tab,artistId,boardId,!!form,!!id])
  const [loading,progress]=useState(false)
  const pair=selected.flatMap(key=>rows.find(r=>r.id===key)??[])
  const actions:VisualActions={inspect,addBoard:assign,pair,select:r=>{
    if(selected.includes(r.id)){select(selected.filter(v=>v!==r.id));return}
    if(selected.length===2){notice('已有两组对照，请先移除其中一组。');return}
    select([...selected,r.id])
  }}
  const ops={boards,commit:async(b:Board)=>{
    const saved=await api.saveBoard(b)
    setBoards(prev=>prev.some(r=>r.id===saved.id)?prev.map(v=>v.id===saved.id?saved:v):[...prev,saved])
    return saved
  },drop:async(key:string)=>{await api.deleteBoard(key);setBoards(prev=>prev.filter(v=>v.id!==key))}}
  function openArtist(key:string){
    inspect('');toggle('资料库');chooseArtist(key);scroller.current?.scrollTo(0,0)
  }
  function nav(t:string){
    toggle(t);chooseArtist('');scroller.current?.scrollTo(0,0)
    if(t==='资料库'&&tab==='资料库'){search('');filter('全部')}
  }
  function chooseCategory(name:string){
    chooseArtist('');filter(name);search('');scroller.current?.scrollTo(0,0)
  }
  function create(keys:string[]=[]){
    const entry=blank()
    if(!picks&&!mood&&person){entry.author=person.title;entry.related=[person.id]}
    else if(!keys.length&&!mood){
      entry.type=kinds.find(k=>k===cat)??'作品'
      entry.status=cat==='作者'?'关注':cat==='开源工具'?'候选工具':'待看'
    }
    if(keys.length){entry.images=keys;entry.cover=keys[0]}
    editor(entry)
  }
  useEffect(()=>{
    if(id||form||picks||data||comparing||membership)return
    progress(false)
    return listenImages(dropId,keys=>{
      if(document.querySelector('dialog[open]')){void api.discard(keys);return}
      create(keys)
    },notice,progress)
  },[id,form,picks,data,comparing,membership,dropId,rows])

  async function load(){
    error('')
    try{list(await api.list());setBoards(await api.boards());locate(await api.info())}catch(e){error(String(e))}
  }
  useEffect(()=>{void load()},[])
  useEffect(()=>{more(80)},[cat,q])
  useEffect(()=>{
    if(!message)return
    const t=setTimeout(()=>notice(''),8000)
    return()=>clearTimeout(t)
  },[message])
  useEffect(()=>{
    const fn=(e:KeyboardEvent)=>{
      if(id||form||document.querySelector("dialog[open]"))return
      if((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='k'){
        e.preventDefault();document.querySelector<HTMLInputElement>(picks?'.picks .find-box input':'.center-panel .find-box input')?.select();return
      }
      if(picks)return
      if(e.key==='Escape')settings(false)
      if((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='n'){e.preventDefault();create()}
    }
    window.addEventListener('keydown',fn)
    return()=>window.removeEventListener('keydown',fn)
  },[id,form,picks,tab,person,cat])
  const update=async(r:Entry)=>{
    const saved=await api.save(r)
    list(prev=>prev.find(v=>v.id===saved.id)?prev.map(v=>v.id===saved.id?saved:v):[saved,...prev])
    return saved
  }
  async function run(action:'import'|'export'|'backup'){
    if(busy)return
    pending(true)
    try{
      if(action==='import'){
        const report=await api.importLibrary()
        if(!report)return
        await load();filter('全部');search('')
        notice('已新增 '+report.added+' 条，更新 '+report.updated+' 条，跳过 '+report.skipped+' 条。'+
          (report.conflicts?.length?'需核对 '+report.conflicts.join('、'):''))
      }else{
        const path=await (action==='export'?api.exportLibrary():api.backup())
        if(path)notice('已保存到 '+path)
      }
    }catch(e){notice(String(e))}finally{pending(false)}
  }
  const words=q.trim().toLowerCase().split(/\s+/).filter(Boolean)
  const hits=rows.flatMap(r=>{
    if(cat!=='全部'&&(cat==='我的收藏'?r.favorite!=='1':r.type!==cat))return []
    const terms=words.map(w=>Object.entries(r).filter(([k,v])=>!['images','cover'].includes(k)&&String(v).toLowerCase().includes(w)).map(([k])=>labels[k]||k))
    if(terms.some(a=>a.length===0))return []
    return [{r,matched:words.map((word,i)=>word+' → '+terms[i].join('、')).join('  /  ')}]
  })
  if(order==='题名')hits.sort((a,b)=>a.r.title.localeCompare(b.r.title,'zh-CN'))
  if(order==='作品日期')hits.sort((a,b)=>(b.r.date||'').localeCompare(a.r.date||''))
  if(order==='收藏优先')hits.sort((a,b)=>Number(b.r.favorite==='1')-Number(a.r.favorite==='1'))
  const slice=hits.slice(0,limit)
  const open=(r:Entry)=>r.type==='作者'?openArtist(r.id):inspect(r.id)
  const activeBoard=boards.find(b=>b.id===boardId)??boards[0]
  return <>
    <div className={'workspace'+(small?' compact':'')}>
    <Rail tab={tab} rows={rows} nav={nav} choose={chooseCategory} cat={cat} artist={person} profile={openArtist}
      small={small} collapse={()=>fold(!small)} settings={()=>settings(true)} scan={scanLabel}/>
    {(visited||picks)&&<div className="pick-panel" hidden={!picks}><Picks onReference={inspect} reportScan={reportScan}/></div>}
    {!picks&&<div className="center-panel" id={dropId} data-file-drop-target="" ref={scroller}>
    {mood?<Boards {...ops} id={boardId} choose={chooseBoard} actions={actions} rows={rows} size={size} resize={resize} create={()=>create()}/>:
    person?<Artist key={person.id} actions={actions} person={person} rows={rows} close={()=>chooseArtist('')} create={()=>create()} edit={()=>editor(person)} size={size} resize={resize}/>:
    <main className="catalog">
      <div className="work-head">
        <h1>{cat==='全部'?'全部资料':cat}<em>{hits.length}</em></h1>
        <Find placeholder="搜索题名、作者、标签或笔记" name="搜索资料" value={q} onChange={search}/>
        <button className="solid" title="收录资料，或直接拖入图片（Ctrl + N）" onClick={()=>create()}><Plus/>收录资料</button>
      </div>
      <div className="view-line">
        {small&&<Popover label="切换资料分类" caption={<>{cat==='全部'?'全部分类':cat}<ChevronDown/></>}>
          {(['全部','我的收藏',...kinds] as const).map(name=><button data-dismiss key={name} aria-pressed={cat===name} onClick={()=>chooseCategory(name)}>{name}</button>)}
        </Popover>}
        <span className="muted-tip">拖入图片或粘贴截图收录</span>
        <div className="layout">
          <Popover label="资料排序" caption={<><ArrowUpDown/>{order}</>}>
            {['收录顺序','作品日期','题名','收藏优先'].map(t=><button key={t} aria-pressed={t===order} data-dismiss onClick={()=>sort(t)}>{t}</button>)}
          </Popover>
          {grid&&<WidthControl size={size} resize={resize}/>}
          <div className="switcher">
            <button title="列表" aria-label="列表" aria-pressed={!grid} onClick={()=>showGrid(false)}><List/></button>
            <button title="封面视图" aria-label="封面视图" aria-pressed={grid} onClick={()=>showGrid(true)}><Grid2X2/></button>
          </div>
        </div>
      </div>
      {fatal?<div className="nothing" role="alert">资料读取失败　{fatal} <button onClick={load}>重试</button></div>:<>
      {grid?<Wall size={size} actions={{...actions,inspect:key=>open(rows.find(v=>v.id===key)!)}} rows={slice.map(h=>h.r)} matched={slice.map(h=>h.matched)}/>:
      <div className="records">
        <div className="line th"><span></span><span>题名</span><span>作者 / 项目</span><span>标签</span><span>年份</span><span></span></div>
        {slice.map(({r,matched})=>{
          const Icon=sectionIcons[r.type]
          return <div key={r.id} className="entry-row">
          <button className="line record" onClick={()=>open(r)}>
            <span className="seq" title={r.type}>{r.cover?<img src={'/covers/'+r.cover} alt=""/>:<Icon/>}</span>
            <span className="title" title={r.title}><b>{r.title}</b>{r.favorite==='1'&&<Heart className="liked" size={14} fill="currentColor"/>}
              {images(r).length>1&&<i><Images/>{images(r).length}</i>}
              {matched&&<small>{matched}</small>}</span>
            <span title={r.author}>{r.author}</span>
            <span className="keywords" title={r.tags.join(' · ')}>{r.tags.join(' · ')||'—'}</span><span className="year">{r.date?.slice(0,4)||'—'}</span>
          </button>
          <div className="quick-actions">
            <button className="icon" title="加入灵感板" aria-label={'分组 '+r.title} onClick={()=>assign(r)}><FolderPlus/></button>
            <button className="icon" title="加入对照" aria-label={'对照 '+r.title} aria-pressed={selected.includes(r.id)} onClick={()=>actions.select(r)}>{selected.includes(r.id)?<Check/>:<Columns2/>}</button>
          </div>
        </div>})}
      </div>}
      {hits.length===0&&<div className="nothing"><Layers/><p>{q?'没有查到匹配的资料。':'这个分类里还没有资料。'}</p><button onClick={()=>{filter('全部');search('')}}>查看全部</button></div>}
      {hits.length>limit&&<button className="more" onClick={()=>more(limit+80)}>继续显示 · 还有 {hits.length-limit} 条</button>}
      </>}
    </main>}
    </div>}
    </div>
    {pair.length>0&&!picks&&<div className="compare-bar">
      {pair.map(r=><button key={r.id} title={'移除 '+r.title} onClick={()=>actions.select(r)}><span>{r.title}</span><X size={15}/></button>)}
      <button disabled={pair.length!==2} onClick={()=>compare(true)}>{pair.length===2?'并排对照':'再选一组'}<Columns2 size={17}/></button>
    </div>}
    {id&&!form&&rows.some(r=>r.id===id)&&<Inspector key={id} actions={actions} openArtist={openArtist} rows={rows} id={id} change={inspect} save={async r=>{await update(r)}} edit={editor}
      useInShoot={r=>{localStorage.setItem('darkroom-ref',JSON.stringify({id:r.id,title:r.title,author:r.author}));window.dispatchEvent(new Event('darkroom-reference'));inspect('');nav('选片台')}}/>}
    {form&&<Editor initial={form} close={()=>editor(null)} all={rows} save={async r=>{
      const v=await update(r)
      if(!r.id&&mood&&activeBoard){
        try{await ops.commit({...activeBoard,entries:[...activeBoard.entries,v.id]})}catch(e){notice('已收录，加入灵感板失败。'+String(e))}
      }
      filter('全部');search('');inspect(v.id)
    }}/>}
    {comparing&&pair.length===2&&<Compare pair={pair} close={()=>compare(false)}/>}
    {membership&&<Membership entry={membership} {...ops} close={()=>assign(null)}/>}
    {data&&<DataDialog dir={dir} close={()=>settings(false)} busy={busy} run={run}/>}
    {loading&&!form&&!picks&&<div className="toast" role="status">正在生成本地预览…</div>}
    {message&&<button className="toast" onClick={()=>notice('')} role="status">{message}<X/></button>}
  </>
}
createRoot(document.getElementById('root')!).render(<Studio/>)
