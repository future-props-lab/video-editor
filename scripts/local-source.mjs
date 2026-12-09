import {createRequire} from 'node:module';
/** Launch the explicitly migrated original-account Go workspace. */
import {readFile,lstat,mkdir,open,stat,access} from 'node:fs/promises';
import {constants} from 'node:fs';
import {execFile,spawn} from 'node:child_process';
import {promisify} from 'node:util';
import {fileURLToPath} from 'node:url';
import {isAbsolute,resolve} from 'node:path';
const execute=promisify(execFile),repo=fileURLToPath(new URL('../',import.meta.url));
const args=process.argv.slice(2),action=args.shift()||'status';let manifest=resolve(repo,'.runtime/local-source.json');
if(args.length){if(args.length!==2||args[0]!=='--runtime')throw Error('用法: start|open|status|stop|resume --runtime <私有配置>');manifest=resolve(args[1])}
if(!['start','open','status','stop','resume'].includes(action))throw Error('不支持的本地源码操作');
const st=await lstat(manifest);if(!st.isFile()||st.isSymbolicLink()||(st.mode&0o077))throw Error('需要私有常规运行配置');
const q=JSON.parse(await readFile(manifest,'utf8'));
const fields=['mode','version','application','application_binary','application_root','application_port','web_root','environment'];
const required=['version','application','application_binary','application_root','application_port','web_root','environment'];
if(q.version!==2||q.application!=='dsh-video-editor'||Object.keys(q).some(k=>!fields.includes(k))||required.some(k=>!(k in q)))throw Error('本地源码配置不属于本应用');
if(q.version===2){
 if(q.mode!=='embedded')throw Error('单进程配置不能依赖独立 Core');
 const owner=JSON.parse(await readFile(resolve(q.application_root,'go-owner.json'),'utf8'));
 if(owner.application_id!==q.application||owner.runtime!=='go'||owner.embedded_core!==true)throw Error('现有数据尚未显式迁入单进程模式；保留原账号、项目与素材，不新建替代数据');
}
for(const k of ['application_binary','application_root','web_root'])if(typeof q[k]!=='string'||!isAbsolute(q[k]))throw Error('需要明确的绝对路径');
if(!Number.isInteger(q.application_port)||q.application_port<1024||q.application_port>65535)throw Error('端口无效');
for(const [k,v] of Object.entries(q.environment))if(!/^FPL_[A-Z_]+$/.test(k)||typeof v!=='string'||(v&&!isAbsolute(v)))throw Error('引擎配置无效');
const env={...process.env,...q.environment};
if(action==='start'||action==='open'){
 for(const key of ['FPL_MEDIA_ENGINE_PYTHON','FPL_MEDIA_ENGINE_SCRIPT','FPL_MEDIA_ENGINE_TOOL_DIRECTORY'])if(!q.environment[key])throw Error('本地预览配置缺失：'+key);
 const python=await stat(q.environment.FPL_MEDIA_ENGINE_PYTHON),script=await stat(q.environment.FPL_MEDIA_ENGINE_SCRIPT),tools=await stat(q.environment.FPL_MEDIA_ENGINE_TOOL_DIRECTORY);
 if(!python.isFile()||!script.isFile()||!tools.isDirectory())throw Error('本地预览运行路径不可用');
 await access(q.environment.FPL_MEDIA_ENGINE_PYTHON,constants.X_OK);await access(q.environment.FPL_MEDIA_ENGINE_SCRIPT,constants.R_OK);await access(resolve(q.environment.FPL_MEDIA_ENGINE_TOOL_DIRECTORY,'ffmpeg'),constants.X_OK);
}
// Only this provider's public CLI is allowed here. Shared/other processes are
// never started, stopped or probed by a workshop source launcher.
async function cli(operation){const a=[operation,'--data-root',q.application_root];if(operation==='start')a.push('--port',String(q.application_port),'--web-root',q.web_root,'--desktop-entry');try{return JSON.parse((await execute(q.application_binary,a,{env,timeout:240000,maxBuffer:1<<20})).stdout)}catch(e){throw Error((e.stderr||e.message).trim())}}
if(action==='stop'||action==='resume'){console.log(JSON.stringify({application:await cli(action)}))}
else if(action==='status'){console.log(JSON.stringify({mode:'embedded',application:await cli('status')}))}
else{const application=await cli('start');if(!application.ready)throw Error('服务尚未就绪');const url=`http://127.0.0.1:${q.application_port}/__desktop/entry`;console.log(JSON.stringify({ready:true,url}));
 if(action==='open'){const electron=await (await import(createRequire(resolve(repo,'desktop/package.json')).resolve('@fpl/desktop-runtime/development-app'))).developmentDesktopExecutable({root:repo,id:'video-editor',title:'视频剪辑工坊'}),state=resolve(q.application_root,'desktop');await mkdir(state,{recursive:true,mode:0o700});const log=await open(resolve(state,'desktop.log'),'a',0o600);const desktopEnv={...env,FPL_APPLICATION_LOCAL_URL:url,FPL_APPLICATION_LOCAL_STATE:state,FPL_APPLICATION_RUNTIME:manifest};delete desktopEnv.ELECTRON_RUN_AS_NODE;const child=spawn(electron,[resolve(repo,'desktop/local-source.mjs')],{cwd:repo,env:desktopEnv,detached:true,stdio:['ignore',log.fd,log.fd]});await new Promise((resolve,reject)=>{child.once('spawn',resolve);child.once('error',reject)});child.unref();await log.close()}
}
