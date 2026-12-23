import {useState} from 'react'
import {Archive,Download,RotateCcw,Upload,X} from 'lucide-react'
import {api,type RestorePreview} from './api'
import {useModal} from './Visual'
import {Application} from '@wailsio/runtime'

export function DataDialog({dir,close,busy,run}:{dir:string;close:()=>void;busy:boolean;run:(a:'import'|'export'|'backup')=>Promise<void>}){
  const d=useModal()
  const [preview,set]=useState<RestorePreview|null>(null)
  const [saving,lock]=useState(false),[failed,warn]=useState(''),[path,switched]=useState('')
  async function restore(){
    lock(true);warn('')
    try{
      if(!preview)set(await api.prepareRestore())
      else {const rollback=await api.confirmRestore(preview.token);switched(rollback);localStorage.removeItem('darkroom-ref');localStorage.removeItem('darkroom.lastSession')}
    }catch(e){warn(String(e))}finally{lock(false)}
  }
  async function exit(){
    if(saving||path)return
    if(preview)await api.cancelRestore(preview.token)
    close()
  }
  return <dialog ref={d} className="data" onCancel={e=>{e.preventDefault();void exit()}}>
    <div className="dialog-head"><h2>{path?'恢复准备完成':preview?'核对备份':'本地数据'}</h2>
      {!path&&<button className="icon" aria-label="关闭数据窗口" onClick={exit} disabled={saving}><X/></button>}</div>
    <div className="data-text">
      {path?<><p>下次启动时将进入恢复后的资料库。当前工作区已保留，恢复前的备份位于</p>
        <code>{path}</code><p>退出后，请重新打开摄影手记。到选片台重新定位原片文件夹。</p>
        <button className="solid" onClick={()=>Application.Quit()}>退出应用</button></>:
      preview?<><p>已检查 ZIP 文件。确认后，软件会先备份当前工作区，再于下次启动时切换到下面这份资料。</p>
        <dl>{Object.entries({'资料':preview.records,'灵感板':preview.boards,'参考图片':preview.covers,'拍摄场次':preview.sessions,'照片索引':preview.photos}).map(([k,v])=><div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}</dl>
        <p>仅恢复自己的可信备份。保留原有选片，恢复后需要重新定位照片文件夹。请核对上述数量。</p>
        <div className="inline"><button disabled={saving} onClick={exit}>取消恢复</button><button disabled={saving} className="solid" onClick={restore}>{saving?'正在处理…':'确认恢复'}</button></div></>:
      <><h3>当前工作区</h3><code>{dir}</code>
        <p>首次从 0.2 升级时，软件会在原数据目录保存一份「升级前-0.2」备份。</p>
        <h3>资料迁移</h3><p>用 JSON 交换资料文字和网址。导入会保留已编辑的同编号记录。图片、分组和选片请使用工作区备份。</p>
        <div className="inline"><button disabled={busy||saving} onClick={()=>{close();void run('import')}}><Upload/>导入资料</button>
        <button disabled={busy||saving} onClick={()=>{close();void run('export')}}><Download/>导出资料</button></div>
        <h3>备份与恢复</h3><p>ZIP 包含资料、灵感板、预览、选片和私人路径。原片需单独备份。选择 ZIP 后先预览，确认后切换工作区。</p>
        <div className="inline"><button className="solid" disabled={busy||saving} onClick={()=>{close();void run('backup')}}><Archive/>生成备份</button>
        <button onClick={restore} disabled={busy||saving}><RotateCcw/>{saving?'正在校验…':'恢复备份'}</button></div></>}
      {failed&&<p role="alert">{failed}</p>}
    </div>
  </dialog>
}
