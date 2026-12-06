import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {createRequire} from 'node:module';
import {readFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {createHash} from 'node:crypto';
const {test,expect}=createRequire(new URL('../web/package.json',import.meta.url))('@playwright/test');
const repo=fileURLToPath(new URL('../',import.meta.url)),sha=b=>createHash('sha256').update(b).digest('hex');
test('original local entry, historical originals and native editor',async({page,context},info)=>{
 info.annotations.push({type:'twp',description:'local-source.usable'});
 const runtimeFile=process.env.FPL_SOURCE_RUNTIME||resolve(repo,'.runtime/local-source.json'),q=JSON.parse(await readFile(runtimeFile,'utf8')),base=`http://127.0.0.1:${q.application_port}`;
 const publication=JSON.parse(await readFile(resolve(q.application_root,'source-publication.json'),'utf8'));
 const provider=JSON.parse(await readFile(resolve(q.application_root,'application-source-publication.json'),'utf8'));
 const report={checks:[],pageErrors:[],badResponses:[],modelsCalled:0,versions:{binarySHA256:sha(await readFile(q.application_binary)),coreMode:q.version===2?'embedded':'external-migration',...(q.core_binary?{coreBinarySHA256:sha(await readFile(q.core_binary))}:{}),webManifestSHA256:sha(await readFile(resolve(q.web_root,'.vite/manifest.json')))}};
 page.on('pageerror',e=>report.pageErrors.push(e.message));page.on('response',r=>{if(r.status()>=400&&new URL(r.url()).pathname.startsWith('/v1/'))report.badResponses.push({status:r.status(),path:new URL(r.url()).pathname.replace(/[a-f0-9-]{20,}/g,'<id>')})});
 page.on('request',r=>{if(r.method()==='POST'&&/\/(image-generations|video-generations|audio-generations|generation-batches)/.test(r.url()))report.modelsCalled++});
 const shot=async name=>info.attach(name,{body:await page.screenshot({fullPage:true}),contentType:'image/png'});
 const readyEditor=async()=>{await expect(page.getByLabel('项目名称',{exact:true})).toBeVisible();await expect(page.locator('.ve-save-state')).toContainText('已自动保存');};
 const closeSession=async()=>page.evaluate(async()=>{const r=await fetch('/v1/auth/me');if(!r.ok)return;const me=await r.json(),request={scope:JSON.stringify(['dsh-video-editor',me.user.id]),pending:[]};window.dispatchEvent(new CustomEvent('fpl:close-editor-session',{detail:request}));await Promise.all(request.pending)});
 const restart=async()=>{const run=promisify(execFile);await run(process.execPath,[resolve(repo,q.version===2?'scripts/application.mjs':'scripts/local-source.mjs'),'stop','--runtime',runtimeFile],{cwd:repo,timeout:240000});await run(process.execPath,[resolve(repo,q.version===2?'scripts/application.mjs':'scripts/local-source.mjs'),'start','--runtime',runtimeFile],{cwd:repo,timeout:240000});};
 let savedPath,savedValue,savedURL;
 const get=async path=>{const r=await context.request.get(base+path,{timeout:120000});expect(r.status(),path).toBe(200);return r};
 try{
  await test.step('Use the original local entry and verify account and source scope',async()=>{
   await page.goto(base+'/__desktop/entry');await expect(page.getByRole('button',{name:'本地进入',exact:true})).toBeVisible();await shot('local-entry');
   const login=page.waitForResponse(r=>new URL(r.url()).pathname==='/v1/app/local-session');await page.getByRole('button',{name:'本地进入',exact:true}).click();expect((await login).status()).toBe(200);await expect(page.getByRole('heading',{name:'我的视频剪辑工程',exact:true})).toBeVisible();await expect(page).toHaveURL(base+'/apps/video-editor');
   const me=await(await get('/v1/auth/me')).json();expect(me.user.id).toBe(publication.account_id);expect(publication.scope).toBe('video');await get('/v1/core/model-providers');report.checks.push('original identity, local desktop entry and original model catalogue');
   await page.goto(base+'/apps/video-editor');await page.waitForLoadState('domcontentloaded');await page.evaluate(()=>document.fonts.ready);await shot('original-library');
  });
  await test.step('Open real original bytes through the authenticated provider',async()=>{
   const original=provider.Originals.find(x=>x.ByteSize>0&&x.ByteSize<8*1024*1024);expect(original).toBeTruthy();const r=await get(`/v1/files/${original.AssetID}/content`);expect(sha(await r.body())).toBe(original.ContentSHA256);report.checks.push('historical original full digest');
  });
  await test.step('Read and open a preserved timeline without changing it',async()=>{
 const list=await(await get('/v1/video-editor/projects')).json();expect(list.items.length).toBeGreaterThan(0);const project=list.items.find(x=>!x.title.startsWith('本机迁入验收'));const timeline=await(await get(`/v1/video-editor/projects/${project.id}/timeline`)).json();report.originalProjects=list.items.length;const before=sha(Buffer.from(JSON.stringify(timeline)));
 await page.goto(`${base}/apps/video-editor/projects/${project.id}/editor`);await expect(page.getByLabel('上传素材（可多选）',{exact:true})).toBeAttached();await page.waitForLoadState('domcontentloaded');await page.evaluate(()=>document.fonts.ready);await expect.poll(()=>page.locator('.ve-asset img').evaluateAll(items=>items.filter(x=>x.complete&&x.naturalWidth>0).length),{timeout:120000}).toBeGreaterThan(0);await shot('historical-timeline');
 const assets=await(await get(`/v1/video-editor/projects/${project.id}/assets`)).json();const video=assets.items.find(x=>x.mediaKind==='video'&&x.proxyUrl);expect(video).toBeTruthy();await page.getByRole('button',{name:`预览素材“${video.displayName}”，双击添加到时间轴`,exact:true}).click();const player=page.locator('video.ve-source-media');await expect(player).toBeVisible();await expect.poll(()=>player.evaluate(v=>v.readyState>=2&&v.videoWidth>0),{timeout:120000}).toBe(true);await page.getByRole('button',{name:'播放',exact:true}).click();await expect.poll(()=>player.evaluate(v=>v.currentTime),{timeout:30000}).toBeGreaterThan(0.25);await page.getByRole('button',{name:'暂停',exact:true}).click();await shot('historical-proxy-playback');report.checks.push('historical thumbnail decoded and retained video proxy actually played');await page.getByRole('button',{name:'节目监视器',exact:true}).click();
 const after=await(await get(`/v1/video-editor/projects/${project.id}/timeline`)).json();expect(sha(Buffer.from(JSON.stringify(after)))).toBe(before);report.checks.push('preserved timeline and original project editor');
});

  await test.step('Create a separate clip project and save a timeline edit through the native UI',async()=>{
   await page.goto(base+'/apps/video-editor');const created=page.waitForResponse(r=>r.request().method()==='POST'&&new URL(r.url()).pathname==='/v1/video-editor/projects');await page.getByRole('button',{name:'新建剪辑',exact:true}).first().click();const p=await(await created).json();expect(p.id).toBeTruthy();
   const title='本机迁入验收 '+new Date().toISOString();await page.getByLabel('项目名称',{exact:true}).fill(title);await page.getByLabel('项目名称',{exact:true}).press('Enter');await expect.poll(async()=> (await(await get('/v1/video-editor/projects/'+p.id)).json()).title).toBe(title);
   const before=await(await get(`/v1/video-editor/projects/${p.id}/timeline`)).json();await page.getByRole('button',{name:'视觉轨',exact:true}).click();await expect.poll(async()=> (await(await get(`/v1/video-editor/projects/${p.id}/timeline`)).json()).document.tracks.length).toBe(before.document.tracks.length+1);
   await page.getByRole('button',{name:'纯色黑幕',exact:true}).click();await expect.poll(async()=> (await(await get(`/v1/video-editor/projects/${p.id}/timeline`)).json()).document.tracks.flatMap(x=>x.clips||[]).length).toBe(1);
   await page.getByRole('button',{name:'导出视频',exact:true}).click();await page.getByRole('button',{name:/1280.*720.*30 FPS/}).click();await page.getByRole('button',{name:'运行预检',exact:true}).click();await expect(page.getByText(/预检通过/)).toBeVisible();const rendering=page.waitForResponse(r=>r.request().method()==='POST'&&new URL(r.url()).pathname===`/v1/video-editor/projects/${p.id}/renders`);await page.getByRole('button',{name:'开始确定性渲染',exact:true}).click();const task=await(await rendering).json();await expect.poll(async()=> (await(await get(`/v1/video-editor/projects/${p.id}/renders/${task.id}`)).json()).status,{timeout:180000,intervals:[1000,2000]}).toBe('completed');const complete=await(await get(`/v1/video-editor/projects/${p.id}/renders/${task.id}`)).json();const output=await get(`/v1/files/${complete.outputAssetId}/content`),bytes=await output.body();expect(bytes.subarray(4,8).toString()).toBe('ftyp');report.renderedSHA256=sha(bytes);report.renderedBytes=bytes.length;await info.attach('rendered-new-clip',{body:bytes,contentType:'video/mp4'});
   savedPath=`/v1/video-editor/projects/${p.id}/timeline`;savedValue=(await(await get(savedPath)).json()).document;savedURL=page.url();report.checks.push('created own project, renamed and saved native timeline edit');await shot('new-project-saved');
  });
  await test.step('Inspect the editor in both themes and both viewport sizes',async()=>{
   for(const [width,height,theme] of [[1440,1000,'light'],[1440,1000,'dark'],[390,844,'dark'],[390,844,'light']]){
    await page.setViewportSize({width,height});await page.evaluate(theme=>{localStorage.setItem('future_props_theme',theme)},theme);await readyEditor();await closeSession();await page.reload();await page.waitForLoadState('domcontentloaded');await page.evaluate(()=>document.fonts.ready);await expect(page.locator('html')).toHaveAttribute('data-theme',theme);await readyEditor();await shot(`${width}-${theme}`);
    expect(await page.locator('body').evaluate(e=>e.scrollWidth<=Math.max(e.clientWidth,window.innerWidth)+2)).toBe(true);
   }
   report.checks.push('native editor wide/narrow and light/dark');
  });
  await test.step('Keep the saved edit through reload and a normal same-root service restart',async()=>{
   await readyEditor();await closeSession();await page.reload();await page.waitForLoadState('domcontentloaded');await page.evaluate(()=>document.fonts.ready);await readyEditor();expect((await(await get(savedPath)).json()).document).toEqual(savedValue);await closeSession();await page.goto('about:blank');await restart();await page.goto(savedURL);await page.waitForLoadState('domcontentloaded');await page.evaluate(()=>document.fonts.ready);expect((await(await get(savedPath)).json()).document).toEqual(savedValue);await readyEditor();await shot('after-normal-restart');report.checks.push('reload and public CLI same-root stop/start preserved new content');
  });
  expect(report.pageErrors).toEqual([]);expect(report.badResponses).toEqual([]);expect(report.modelsCalled).toBe(0);
 }finally{
  await page.evaluate(async()=>{const r=await fetch('/v1/auth/me');if(!r.ok)return;const me=await r.json(),request={scope:JSON.stringify(['dsh-video-editor',me.user.id]),pending:[]};window.dispatchEvent(new CustomEvent('fpl:close-editor-session',{detail:request}));await Promise.all(request.pending)}).catch(()=>{});
  await info.attach('acceptance-summary',{body:Buffer.from(JSON.stringify(report,null,2)),contentType:'application/json'});
 }
});
