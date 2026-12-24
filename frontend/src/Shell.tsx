import {useEffect,useRef,useState,type ReactNode} from 'react'
import {createPortal} from 'react-dom'
import {Aperture,Bookmark,BookOpen,Camera,ChevronDown,CodeXml,Database,Grid2X2,Heart,Images,Keyboard,LayoutGrid,LibraryBig,PanelLeftClose,PanelLeftOpen,Search,UserRound,Users,X} from 'lucide-react'
import {type Entry,kinds} from './api'

type NavProps={tab:string;nav:(t:string)=>void;rows:Entry[];cat:string;choose:(name:string)=>void;artist?:Entry;profile:(id:string)=>void;settings:()=>void;scan:string;small:boolean;collapse:()=>void}
export const sectionIcons={作者:Users,作品:Images,文献:BookOpen,开源工具:CodeXml,我的收藏:Heart,全部:Grid2X2}
export const screens=['选片台','资料库','灵感板']
export function Rail({tab,nav,rows,cat,choose,artist,profile,settings,scan,small,collapse}:NavProps){
  const [help,toggle]=useState(false)
  const icons=[Camera,LibraryBig,LayoutGrid]
  const people=rows.filter(r=>r.type==='作者')
  useEffect(()=>{
    function shortcut(e:KeyboardEvent){
      if(e.isComposing||document.querySelector('dialog[open],.shade')||(e.target as HTMLElement)?.closest('textarea,input,select,[contenteditable]'))return
      if(e.key==='?'){e.preventDefault();toggle(true)}
      if(e.key==='\\'&&!e.ctrlKey&&!e.metaKey&&!e.altKey){e.preventDefault();collapse()}
    }
    window.addEventListener('keydown',shortcut)
    return()=>window.removeEventListener('keydown',shortcut)
  })
  return <aside className="rail">
    <div className="rail-brand">
      <span className="brand-symbol" aria-hidden="true"><Aperture strokeWidth={1.8}/></span>
      <strong>摄影手记</strong>
      <button title={small?'展开侧栏':'收起侧栏'} aria-label={small?'展开侧栏':'收起侧栏'} onClick={collapse}>{small?<PanelLeftOpen/>:<PanelLeftClose/>}</button>
    </div>
    <nav aria-label="主要功能">{screens.map((t,i)=>{
      const Icon=icons[i]
      return <button key={t} aria-pressed={t===tab} aria-label={t} title={t} onClick={()=>nav(t)}><Icon/><span>{t}</span>{!i&&scan&&<small>{scan}</small>}</button>
    })}</nav>
    <div className="rail-body">
      {tab==='资料库'&&<>
        <h3>资料分类</h3>
        {(['全部','我的收藏',...kinds] as const).map(name=>{
          const Icon=sectionIcons[name]
          const count=rows.filter(r=>name==='全部'||(name==='我的收藏'?r.favorite==='1':r.type===name)).length
          return <button className="rail-item" key={name} aria-pressed={!artist&&cat===name} onClick={()=>choose(name)}><Icon/><span>{name==='全部'?'全部资料':name}</span><small>{count}</small></button>
        })}
        {!!people.length&&<><h3>摄影师</h3>{people.map(r=>
          <button title={r.title} key={r.id} className="rail-item" aria-pressed={artist?.id===r.id} onClick={()=>profile(r.id)}>
            {r.cover?<img src={'/covers/'+r.cover} alt=""/>:<UserRound/>}<span>{r.title}</span>{r.favorite==='1'&&<Bookmark size={12} fill="currentColor" className="bookmarked"/>}
          </button>)}</>}
      </>}
      <div id="side-boards" hidden={tab!=='灵感板'}/>
      <div id="side-picks" hidden={tab!=='选片台'}/>
    </div>
    <div className="rail-bottom">
      <button onClick={()=>toggle(true)} aria-label="快捷键" title="快捷键  ?"><Keyboard/><span>快捷键</span><kbd>?</kbd></button>
      <button disabled={!!scan} onClick={settings} title={scan?'扫描完成后可备份':'本地数据与备份'} aria-label="本地数据"><Database/><span>本地数据</span></button>
    </div>
    {help&&<Hotkeys close={()=>toggle(false)}/>}
  </aside>
}

function Hotkeys({close}:{close:()=>void}){
  const d=useRef<HTMLDialogElement>(null)
  useEffect(()=>{d.current?.showModal()},[])
  const blocks=[
    ['选片台',['← → ↑ ↓','切换照片或换行'],['Space','打开或收起大图'],['1  2  3','入选、备选、暂缓'],['0','清除取舍'],['Shift + 1–5','评一至五星'],['Shift + 0','清除星级'],['C','双图对照']],
    ['常用操作',['Ctrl + K','聚焦搜索框'],['Ctrl + N','收录资料'],['Ctrl + V','从剪贴板收录图片'],['Ctrl + Enter','保存资料'],['\\','收起或展开侧栏'],['?','查看快捷键'],['Esc','关闭当前浮层']],
    ['双图对照',['←  →','切换右图'],['+  −','同步缩放'],['双击','1:1 与适应窗口切换']],
    ['单图浏览',['F','显示或隐藏胶片条'],['N','记录选片理由'],['+  −','放大或缩小']],
    ['多选与编辑',[navigator.platform.startsWith('Mac')?'⌘ + 单击':'Ctrl + 单击','逐张选择或取消'],['Shift + 单击','选择连续照片'],[navigator.platform.startsWith('Mac')?'⌘ + A':'Ctrl + A','全选筛选结果']],
    ['编辑队列',['E','编辑所选或当前照片'],['Esc','取消选择或剩余任务']]
  ] as const
  return createPortal(<dialog className="keys-dialog" ref={d} onCancel={close}><div className="dialog-head"><h2>快捷键</h2><button aria-label="关闭快捷键" onClick={close}><X/></button></div>
  <div>{blocks.map(([name,...entries])=><section key={name}><h3>{name}</h3>{entries.map(([key,action])=><div key={key}>{action}<kbd>{key}</kbd></div>)}</section>)}</div></dialog>,document.body)
}

export function Sidebar({target,children}:{target:'picks'|'boards';children:ReactNode}){
  const [node,set]=useState<HTMLElement|null>(null)
  useEffect(()=>set(document.getElementById('side-'+target)),[target])
  return node?createPortal(children,node):null
}

export function Popover({label,caption,children,active=false,disabled=false}:{label:string;caption:ReactNode;children:ReactNode;active?:boolean;disabled?:boolean}){
  const [visible,toggle]=useState(false)
  const ref=useRef<HTMLDivElement>(null)
  useEffect(()=>{
    if(!visible)return
    function outside(e:Event){if(!ref.current?.contains(e.target as Node))toggle(false)}
    function esc(e:KeyboardEvent){if(e.key==='Escape'){e.stopPropagation();toggle(false);ref.current?.querySelector('button')?.focus()}}
    document.addEventListener('pointerdown',outside)
    document.addEventListener('focusin',outside)
    window.addEventListener('keydown',esc,true)
    return()=>{document.removeEventListener('pointerdown',outside);document.removeEventListener('focusin',outside);window.removeEventListener('keydown',esc,true)}
  },[visible])
  return <div className="popover" ref={ref}>
    <button className={'control '+(active?'highlighted':'')} aria-label={label} title={label} disabled={disabled} aria-expanded={visible} onClick={()=>toggle(!visible)}>{caption}</button>
    {visible&&<div className="popover-menu" onClick={e=>{if((e.target as HTMLElement).closest('[data-dismiss]'))toggle(false)}}>{children}</div>}
  </div>
}

export function FilterSelect({title,value,choices,select}:{title:string;value:string;choices:string[];select:(s:string)=>void}){
  return <label className="filter-select"><span>{title}</span>
    <select value={value} aria-label={title} onChange={e=>select(e.target.value)}>{choices.map(c=><option key={c}>{c}</option>)}</select><ChevronDown/></label>
}
export function Find({placeholder,name,value,onChange}:{placeholder:string;name:string;value:string;onChange:(s:string)=>void}){
  return <label className="find-box"><Search/><input type="search" aria-label={name} value={value} onChange={e=>onChange(e.target.value)} placeholder={placeholder}/>
    {!value&&<kbd>{navigator.platform.startsWith('Mac')?'⌘ K':'Ctrl K'}</kbd>}</label>
}
