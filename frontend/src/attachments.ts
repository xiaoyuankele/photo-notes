import {Events} from '@wailsio/runtime'
import {api} from './api'

function pasteFile(file:File){
  if(!['image/jpeg','image/png'].includes(file.type)||file.size>24*1024*1024)throw Error('请粘贴 24 MiB 以内的 JPEG 或 PNG 图片')
  return new Promise<string>((resolve,reject)=>{
    const reader=new FileReader()
    reader.onload=()=>api.pasteImage(String(reader.result).split(',')[1]).then(resolve,reject)
    reader.onerror=()=>reject(Error('剪贴板图片无法读取'))
    reader.readAsDataURL(file)
  })
}

// Only inspect an explicit paste event. Never read the clipboard on startup.
export function listenImages(target:string,receive:(keys:string[])=>void,warn:(v:string)=>void,progress:(v:boolean)=>void){
  let active=true
  let loading=0
  function pending(delta:number){loading=Math.max(0,loading+delta);if(active)progress(loading>0)}
  const accept=(keys:string[])=>{
    if(!keys.length)return
    if(!active){void api.discard(keys);return}
    receive(keys)
  }
  const paste=async(e:ClipboardEvent)=>{
    if(document.querySelector('dialog[open]:not(.editor),.shade'))return
    const files=Array.from(e.clipboardData?.files||[])
    if(!files.length)return
    e.preventDefault()
    pending(1)
    const keys:string[]=[]
    try{for(const file of files)keys.push(await pasteFile(file));accept(keys)}
    catch(err){void api.discard(keys);warn(String(err))}
    finally{pending(-1)}
  }
  const off=Events.On('reference-start',e=>{if(e.data===target)pending(1)})
  const unbind=Events.On('reference-drop',e=>{
    if(e.data.target!==target){void api.discard(e.data.keys||[]);return}
    pending(-1)
    if(e.data.error)warn(e.data.error)
    else accept(e.data.keys||[])
  })
  document.addEventListener('paste',paste)
  return()=>{active=false;off();unbind();document.removeEventListener('paste',paste)}
}
