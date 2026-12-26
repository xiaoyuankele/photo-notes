import {useState} from 'react'
import {Archive,Download,RotateCcw,Upload,X} from 'lucide-react'
import {api,type EditBackupInfo,type RestorePreview} from './api'
import {useModal} from './Visual'
import {Application} from '@wailsio/runtime'

function summary(info:EditBackupInfo){
  const units=['B','KiB','MiB','GiB','TiB']
  const index=Math.min(4,Math.floor(Math.log2(Math.max(1,info.bytes))/10))
  return '工程 '+info.projects+' 个 · 成片 '+info.results+' 个 · '+(info.bytes/1024**index).toLocaleString(undefined,{maximumFractionDigits:2})+' '+units[index]
}

export function DataDialog({dir,close,busy,run}:{dir:string;close:()=>void;busy:boolean;run:(a:'import'|'export')=>Promise<void>}){
  const d=useModal()
  const [preview,set]=useState<RestorePreview|null>(null)
  const [saving,lock]=useState(false),[failed,warn]=useState(''),[path,switched]=useState('')
  const [info,showInfo]=useState<EditBackupInfo>()
  const [notice,report]=useState('')
  async function backup(mode:'check'|'light'|'full'){
    if(saving || busy)return
    lock(true);warn('');report('')
    try{
      if(mode==='check'){
        showInfo(undefined)
        showInfo(await api.editBackupInfo())
      }else{
        const file=await (mode==='full'?api.backupWithEdits():api.backup())
        if(file)showInfo(undefined)
        report(file?'已保存到 '+file:'已取消备份')
      }
    }catch(e){
      if(mode==='full')showInfo(undefined)
      warn(String(e))
    }finally{lock(false)}
  }
  async function restore(){
    report('')
    lock(true);warn('')
    try{
      if(!preview)set(await api.prepareRestore())
      else {const rollback=await api.confirmRestore(preview.token);switched(rollback);localStorage.removeItem('darkroom-ref');localStorage.removeItem('darkroom.lastSession')}
    }catch(e){warn(String(e))}finally{lock(false)}
  }
  async function exit(){
    if(saving||path)return
    lock(true)
    try{
      if(preview)await api.cancelRestore(preview.token)
      close()
    }catch(e){warn(String(e));lock(false)}
  }
  return <dialog ref={d} className="data" onCancel={e=>{e.preventDefault();void exit()}}>
    <div className="dialog-head"><h2>{path?'恢复准备完成':preview?'核对备份':'本地数据'}</h2>
      {!path&&<button className="icon" aria-label="关闭数据窗口" onClick={exit} disabled={saving}><X/></button>}</div>
    <div className="data-text">
      {path?<><p>下次启动时将进入恢复后的资料库。旧工作区和原有编辑文件已保留。恢复前的轻量备份不含工程和成片，保存在</p>
        <code>{path}</code><p>退出后，请重新打开摄影手记。到选片台重新定位原片文件夹。</p>
        <button className="solid" onClick={()=>Application.Quit()}>退出应用</button></>:
      preview?<><p>已检查 ZIP 文件。确认后，下次启动时切换到这份资料。旧工作区及其工程保留，自动生成的恢复前轻量备份不含工程和成片。</p>
        <dl>{Object.entries({'资料':preview.records,'灵感板':preview.boards,'参考图片':preview.covers,'拍摄场次':preview.sessions,'照片索引':preview.photos}).map(([k,v])=><div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}</dl>
        <p>{preview.hasEdits?'含编辑文件 · '+summary(preview):'不含编辑工程和成片。重新定位原片也不会找回编辑文件，请使用含编辑备份恢复。'} 不含相机原片。</p>
        <p>仅恢复自己的可信备份。恢复后需要重新定位照片文件夹。请核对上述数量。</p>
        <div className="inline"><button disabled={saving} onClick={exit}>取消恢复</button><button disabled={saving} className="solid" onClick={restore}>{saving?'正在处理…':'确认恢复'}</button></div></>:
      <><h3>备份与恢复</h3><p>ZIP 包含资料、灵感板、预览、选片和私人路径。两种备份都不含原片。轻量备份不含工程和成片。</p>
        <p>含编辑备份会额外保存磁盘上的工程和成片，不含未保存的修改。请先在 PhotoCraft 保存，备份期间暂停修改。</p>
        <div className="inline">
          <button disabled={busy||saving} onClick={()=>backup('light')}><Archive/>轻量备份</button>
          <button disabled={busy||saving} onClick={()=>backup('check')}>{info?'重新统计':'统计编辑文件'}</button>
          <button onClick={restore} disabled={busy||saving}><RotateCcw/>恢复备份</button>
        </div>
        {info && <><p role="status">{summary(info)}（编辑文件大小，非 ZIP 大小）</p>
          <button className="solid" disabled={busy||saving} onClick={()=>backup('full')}>生成含编辑备份</button></>}
        <p><small>基础资料（含预览）合计上限 8 GiB，其中数据库上限 500 MiB。编辑文件最多 10 万个，合计上限 128 GiB，单个工程或成片上限 16 GiB。</small></p>
        <h3>当前工作区</h3><code>{dir}</code>
        <p>从 0.2 或 0.3 升级时，原数据目录内会生成一份「升级前」备份。</p>
        <h3>资料迁移</h3><p>用 JSON 交换资料文字和网址。导入会保留已编辑的同编号记录。图片、分组和选片请使用工作区备份。</p>
        <div className="inline"><button disabled={busy||saving} onClick={()=>{close();void run('import')}}><Upload/>导入资料</button>
        <button disabled={busy||saving} onClick={()=>{close();void run('export')}}><Download/>导出资料</button></div>
        </>}
    </div>
    {notice && <p className="data-feedback" role="status">{notice}</p>}
    {saving && <p className="data-feedback" role="status">正在处理…</p>}
    {failed&&<p className="data-feedback" role="alert">{failed}</p>}
  </dialog>
}
