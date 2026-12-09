/** Native App and source launch share the same owned Go runtime. */
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {readFile,lstat} from 'node:fs/promises';
import {resolve,isAbsolute} from 'node:path';
import {fileURLToPath} from 'node:url';
const repo=fileURLToPath(new URL('../',import.meta.url));

 const runtime=process.env.FPL_APPLICATION_RUNTIME||resolve(repo,'.runtime/local-source.json');
 const st=await lstat(runtime);
 if(!st.isFile()||st.isSymbolicLink()||(st.mode&0o077))throw Error('需要本应用的私有运行配置；未创建替代空库');
 const q=JSON.parse(await readFile(runtime,'utf8'));
 if(q.version!==2||q.mode!=='embedded'||q.application!=='dsh-video-editor'||!isAbsolute(q.application_root))throw Error('本机账号尚未完成 Go 迁入；未启动旧 Python 库');
 const {stdout}=await promisify(execFile)(process.execPath,[resolve(repo,'scripts/local-source.mjs'),'start','--runtime',runtime],{cwd:repo,env:{...process.env,ELECTRON_RUN_AS_NODE:'1'},timeout:240000,maxBuffer:1<<20});
 const started=JSON.parse(stdout);if(!started.ready)throw Error('本应用尚未就绪');
 process.env.FPL_APPLICATION_LOCAL_URL=started.url;
 process.env.FPL_APPLICATION_LOCAL_STATE=resolve(q.application_root,'desktop');
 process.env.FPL_APPLICATION_RUNTIME=runtime;
 await import('./local-source.mjs');
