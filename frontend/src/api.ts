import {Call} from '@wailsio/runtime'
export const kinds=['作者','作品','文献','开源工具'] as const
export type Kind=typeof kinds[number]
export type Entry={
 id:string;type:Kind;title:string;author:string;tags:string[];related:string[];url:string;
 favorite?:string;note?:string;why?:string;practice?:string;date?:string;status?:string;
 checked?:string;evidenceUrl?:string;license?:string;platforms?:string;cover?:string;images?:string[]
}
export type Board={id:string;name:string;parent:string;entries:string[]}
export type EditBackupInfo={projects:number;results:number;bytes:number}
export type CollectItem={
  itemId:string;versionId:string;number:number;revision:number;message:string
  status:'ready'|'saved'|'unchanged'|'unsaved'|'missing'|'conflict'|'failed'|'unsupported'
}
export type RestorePreview=EditBackupInfo & {hasEdits:boolean;token:string;records:number;sessions:number;photos:number;covers:number;boards:number}
export type Session={id:string;name:string;path:string;count:number;offline:boolean;unlinked?:boolean}
export const images=(r:Entry)=>r.images?.length?r.images:r.cover?[r.cover]:[]
export type Item={
  id:string;path:string;bytes:number;mark:string;reason:string;stars:number
  captured:string;camera:string;lens:string;focal:string;aperture:string;shutter:string;iso:string
  raw:boolean;companion:string;missing:boolean;preview:string
  changed?:boolean;previousMark?:string;previousReason?:string;previousStars?:number
}
export type ScanState={token:string;phase:string;done:number;total:number;updated:number;reused:number;running:boolean;cancelled:boolean;error:string;session?:Session}
export type EditVersion={
  id:string;number:number;created:string;finished:string
  revision:number;working:boolean;history:{revision:number;finished:string;ready:boolean;project:boolean}[]
  rawWidth?:number;rawHeight?:number
  ready:boolean;project:boolean;archived:boolean;sourceMismatch:boolean;warning:string
}
export type EditState={
  openFailed:boolean
  available:boolean;message:string;versions:EditVersion[];active:string;warning:string
}
type Report={added:number;updated:number;skipped:number;conflicts:string[]}
const invoke=<T,>(method:string,...args:unknown[]):Promise<T> => Call.ByName('main.Studio.'+method,...args) as Promise<T>
export const api={
  editIndex:()=>invoke<Record<string,{drafts:number;results:number;pending:number}>>('EditIndex'),
  list:()=>invoke<Entry[]>('Records'),
  save:(entry:Entry)=>invoke<Entry>('Save',entry),
  pickImages:()=>invoke<string[]>('PickImages'),
  pasteImage:(data:string)=>invoke<string>('PasteImage',data),
  discard:(keys:string[])=>invoke<void>('DiscardImages',keys),
  boards:()=>invoke<Board[]>('Boards'),
  saveBoard:(value:Board)=>invoke<Board>('SaveBoard',value),
  deleteBoard:(id:string)=>invoke<void>('DeleteBoard',id),
  prepareRestore:()=>invoke<RestorePreview|null>('PrepareRestore'),
  confirmRestore:(token:string)=>invoke<string>('ConfirmRestore',token),
  cancelRestore:(token:string)=>invoke<void>('CancelRestore',token),
  relocate:(id:string)=>invoke<Session|null>('Relocate',id),
  startScan:(action:string,id:string)=>invoke<ScanState|null>('StartScan',action,id),
  scanState:()=>invoke<ScanState>('ScanState'),
  cancelScan:(token:string)=>invoke<void>('CancelScan',token),
  source:(id:string,extra:boolean)=>invoke<void>('Source',id,extra),
  importLibrary:()=>invoke<Report|null>('ImportLibrary'),
  exportLibrary:()=>invoke<string>('ExportLibrary'),
  sessions:()=>invoke<Session[]>('Sessions'),
  getReference:(id:string)=>invoke<Entry|null>('GetReference',id),
  setReference:(id:string,ref:string)=>invoke<void>('SetReference',id,ref),
  chooseFolder:()=>invoke<Session|null>('ChooseFolder'),
  rescan:(id:string)=>invoke<Session>('Rescan',id),
  photos:(id:string)=>invoke<Item[]>('Photos',id),
  photoPage:(id:string,offset:number,limit:number)=>invoke<Item[]>('PhotoPage',id,offset,limit),
  setPick:(id:string,mark:string,reason:string)=>invoke<void>('SetPick',id,mark,reason),
  review:(id:string,mark:string,reason:string,stars:number)=>invoke<void>('Review',id,mark,reason,stars),
  editState:(id:string)=>invoke<EditState>('EditState',id),
  editSelected:(id:string)=>invoke<EditState>('EditSelected',id),
  updateEdit:(id:string,version:string,revision:number)=>invoke<EditState>('UpdateEdit',id,version,revision),
  resumeEdit:(id:string,version:string)=>invoke<EditState>('ResumeEdit',id,version),
  forkRevision:(id:string,version:string,revision:number)=>invoke<EditState>('ForkRevision',id,version,revision),
  openRevisionFolder:(id:string,version:string,revision:number)=>invoke<void>('OpenRevisionFolder',id,version,revision),
  startEdit:(id:string,baseVersion:string)=>invoke<EditState>('StartEdit',id,baseVersion),
  finishEdit:(id:string,version:string)=>invoke<EditState>('FinishEdit',id,version),
  openEditFolder:(id:string,version:string)=>invoke<void>('OpenEditFolder',id,version),
  exportPicks:(id:string)=>invoke<string>('ExportPicks',id),
  info:()=>invoke<string>('Info'),
  editBackupInfo:()=>invoke<EditBackupInfo>('EditBackupInfo'),
  backupWithEdits:()=>invoke<string>('BackupWithEdits'),
  planCollect:(ids:string[])=>invoke<CollectItem[]>('PlanCollect',ids),
  collectOne:(itemId:string,versionId:string,revision:number)=>invoke<CollectItem>('CollectOne',itemId,versionId,revision),
  backup:()=>invoke<string>('Backup'),
}
