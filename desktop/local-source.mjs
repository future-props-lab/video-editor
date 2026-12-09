/** Existing Electron source shell for the verified Go local workspace. */
import {app,BrowserWindow,dialog,Menu,nativeImage,shell} from 'electron';
import {mkdirSync,existsSync} from 'node:fs';
import {readFile,lstat} from 'node:fs/promises';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {isAbsolute,resolve} from 'node:path';
import {configureDesktopPermissions} from '@fpl/desktop-runtime/permissions';
const target=new URL(process.env.FPL_APPLICATION_LOCAL_URL||'');
const state=process.env.FPL_APPLICATION_LOCAL_STATE;
if(!/^http:\/\/127\.0\.0\.1:\d+$/.test(target.origin)||target.pathname!=='/__desktop/entry'||!state||!isAbsolute(state))throw Error('需要已核验的 Go 本机入口和独立运行目录');
const runtimePath=process.env.FPL_APPLICATION_RUNTIME;
if(!runtimePath||!isAbsolute(runtimePath))throw Error('需要明确的本工坊运行配置');
const runtimeStat=await lstat(runtimePath);
if(!runtimeStat.isFile()||runtimeStat.isSymbolicLink()||(runtimeStat.mode&0o077))throw Error('运行配置必须是私有常规文件');
const runtime=JSON.parse(await readFile(runtimePath,'utf8'));
if(runtime.application!=='dsh-video-editor'||!isAbsolute(runtime.application_root)||!isAbsolute(runtime.application_binary)||target.origin!==`http://127.0.0.1:${runtime.application_port}`)throw Error('窗口与本工坊后端归属不符');
const execute=promisify(execFile);
async function service(action,...extra){const {stdout}=await execute(runtime.application_binary,[action,'--data-root',runtime.application_root,...extra],{env:{...process.env,...runtime.environment},timeout:240000,maxBuffer:1<<20});return JSON.parse(stdout)}
mkdirSync(state,{recursive:true,mode:0o700});
app.setName('视频剪辑工坊');app.setPath('userData',state);
if(!app.requestSingleInstanceLock())app.quit();
else{
 let window,closing=false,allowed=false;
 app.on('second-instance',()=>{window?.show();window?.focus()});
 app.on('window-all-closed',()=>app.quit());
 void app.whenReady().then(async()=>{
  const brand=resolve(import.meta.dirname,'../.runtime/assets/brand/video-editor-mark.png');
  const icon=existsSync(brand)?nativeImage.createFromPath(brand):undefined;
  if(process.platform==='darwin'&&icon&&!icon.isEmpty())app.dock.setIcon(icon);
  Menu.setApplicationMenu(Menu.buildFromTemplate([{label:app.name,submenu:[{role:'quit'}]},{role:'editMenu'},{role:'viewMenu'},{role:'windowMenu'}]));
  window=new BrowserWindow({title:app.name,icon,width:1440,height:960,minWidth:390,minHeight:540,webPreferences:{nodeIntegration:false,contextIsolation:true,sandbox:true}});
  configureDesktopPermissions(window.webContents.session,target.origin);
  window.webContents.on('will-navigate',(event,url)=>{if(new URL(url).origin!==target.origin)event.preventDefault()});
  window.webContents.setWindowOpenHandler(({url})=>{
   const u=new URL(url);if(u.origin===target.origin)void window.loadURL(url);else if(u.protocol==='https:')void shell.openExternal(url);return{action:'deny'};
  });
  const unsaved=/editor_not_saved|editor_save_failed/;
  const saveEditors=()=>window.webContents.executeJavaScript(`(async()=>{
    if(location.pathname.startsWith('/__desktop/'))return;
    const response=await fetch('/v1/auth/me');if(response.status===401)return;if(!response.ok)throw Error('无法核对当前账号');
    const me=await response.json(),request={scope:JSON.stringify(['dsh-video-editor',me.user.id]),pending:[]};
    window.dispatchEvent(new CustomEvent('fpl:close-editor-session',{detail:request}));
    const resumes=await Promise.all(request.pending);
    window.__fplNativeResumeEditorSession=async()=>{for(const resume of resumes)await resume()};
   })()`);
  const restore=async()=>{try{await service('resume');await window.webContents.executeJavaScript('window.__fplNativeResumeEditorSession?.()')}catch{}};
  const closeNow=async discard=>{
   if(closing)return;closing=true;
   try{
    if(!discard)await saveEditors();
    const stopped=await service('stop',...(discard?['--discard']:[]));if(stopped.running)throw Error('本工坊后端尚未停止');
    allowed=true;window.close();
   }catch(error){
    const discardable=unsaved.test(String(error.message));
    const choice=await dialog.showMessageBox(window,discardable
     ?{type:'warning',message:'还有未确认保存的编辑内容',detail:'关闭前的保存没有完成。可以重试保存后关闭，或明确放弃这些未保存内容。',buttons:['重试保存并关闭','放弃未保存内容并关闭','继续编辑'],defaultId:0,cancelId:2,noLink:true}
     :{type:'error',message:'保存尚未确认，窗口继续保留',detail:String(error.message),buttons:['重试关闭','继续编辑'],defaultId:0,cancelId:1,noLink:true});
    if(choice.response===0){closing=false;return closeNow(false)}
    if(choice.response===1&&discardable){closing=false;return closeNow(true)}
    await restore();closing=false;
   }
  };
  window.on('close',event=>{
   if(allowed)return;
   event.preventDefault();
   if(closing)return;
   void closeNow(false);
  });
  await window.loadURL(target.href);
 }).catch(error=>{console.error(error.message);app.exit(1)});
}
