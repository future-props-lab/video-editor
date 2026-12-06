import {createRequire} from 'node:module';
import {readFile} from 'node:fs/promises';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
const repo=fileURLToPath(new URL('../',import.meta.url));
const require=createRequire(resolve(repo,'web/package.json'));
const {test,expect,_electron}=require('@playwright/test');

test('Go source desktop enters original account and closes only after editor save',async({},info)=>{
 info.annotations.push({type:'twp',description:'local-source.desktop'});
 const runtimeFile=process.env.FPL_SOURCE_RUNTIME||resolve(repo,'.runtime/local-source.json'),q=JSON.parse(await readFile(runtimeFile,'utf8'));
 const publication=JSON.parse(await readFile(resolve(q.application_root,'source-publication.json'),'utf8'));
 const env={...process.env,FPL_APPLICATION_LOCAL_URL:`http://127.0.0.1:${q.application_port}/__desktop/entry`,FPL_APPLICATION_LOCAL_STATE:info.outputPath('private-profile'),FPL_APPLICATION_RUNTIME:runtimeFile};delete env.ELECTRON_RUN_AS_NODE;
 const app=await _electron.launch({executablePath:createRequire(resolve(repo,'desktop/package.json'))('electron'),args:[resolve(repo,'desktop/local-source.mjs')],cwd:repo,env,timeout:30000});
 let closed=false,savedURL,projectID;const run=promisify(execFile),marker="桌面关闭保存 "+new Date().toISOString();
 try{
  const page=await app.firstWindow();
  let modelsCalled=0;const pageErrors=[];
  page.on('pageerror',e=>pageErrors.push(e.message));
  page.on('request',r=>{if(r.method()==='POST'&&/\/(generation-batches|image-generations|video-generations|audio-generations)/.test(new URL(r.url()).pathname))modelsCalled++});
  await test.step('Open the existing source shell directly at local entry',async()=>{
   await expect(page.getByRole('button',{name:'本地进入',exact:true})).toBeVisible();await page.getByRole('button',{name:'本地进入',exact:true}).click();await expect(page.getByRole('heading',{name:'我的视频剪辑工程',exact:true})).toBeVisible();
   const account=await page.evaluate(async()=>{const r=await fetch('/v1/auth/me');return(await r.json()).user.id});expect(account).toBe(publication.account_id);
   await info.attach('desktop-original-projects',{body:await page.screenshot(),contentType:'image/png'});
  });
  await test.step('Edit only a new acceptance project before native close',async()=>{
   const created=page.waitForResponse(r=>r.request().method()==='POST'&&new URL(r.url()).pathname==='/v1/video-editor/projects');await page.getByRole('button',{name:'新建剪辑',exact:true}).first().click();projectID=(await(await created).json()).id;expect(projectID).toBeTruthy();await page.getByLabel('项目名称',{exact:true}).fill('本机迁入验收 '+marker);await page.getByLabel('项目名称',{exact:true}).press('Enter');await page.getByRole('button',{name:'视觉轨',exact:true}).click();savedURL=page.url();
   await info.attach('desktop-editor-before-close',{body:await page.screenshot(),contentType:'image/png'});
  });
  await test.step('Close through the native window save protocol',async()=>{
   const done=app.waitForEvent('close');await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].close());await done;closed=true;
  });
  expect(JSON.parse((await run(process.execPath,[resolve(repo,q.version===2?'scripts/application.mjs':'scripts/local-source.mjs'),'status','--runtime',runtimeFile])).stdout).application.running).toBe(false);
  await run(process.execPath,[resolve(repo,q.version===2?'scripts/application.mjs':'scripts/local-source.mjs'),'start','--runtime',runtimeFile]);
  const {chromium}=require('@playwright/test'),browser=await chromium.launch({channel:'chrome',headless:true});try{const verify=await browser.newPage();await verify.goto(env.FPL_APPLICATION_LOCAL_URL);await verify.getByRole('button',{name:'本地进入',exact:true}).click();await expect(verify.getByRole('heading',{name:'我的视频剪辑工程',exact:true})).toBeVisible();await verify.goto(savedURL);expect((await verify.evaluate(async id=>(await(await fetch('/v1/video-editor/projects/'+id+'/timeline')).json()),projectID)).document.tracks.length).toBeGreaterThan(0);await expect(verify.getByLabel('项目名称',{exact:true})).toHaveValue('本机迁入验收 '+marker);await info.attach('desktop-edit-after-restart',{body:await verify.screenshot(),contentType:'image/png'});await verify.evaluate(async()=>{const me=await(await fetch('/v1/auth/me')).json(),r={scope:JSON.stringify(['dsh-video-editor',me.user.id]),pending:[]};window.dispatchEvent(new CustomEvent('fpl:close-editor-session',{detail:r}));await Promise.all(r.pending)})}finally{await browser.close()}
  expect(pageErrors).toEqual([]);expect(modelsCalled).toBe(0);
  await info.attach('desktop-result',{body:Buffer.from(JSON.stringify({originalAccount:true,nativeWindowClosedAfterSave:closed,modelsCalled,pageErrors})),contentType:'application/json'});
 }finally{if(!closed)await app.close()}
});
