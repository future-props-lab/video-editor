/** Normal lifecycle uses the explicitly migrated application-owned Go store. */
import {readFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
const args=process.argv.slice(2);
if(args.includes('--legacy-python')){
 process.argv=process.argv.filter(x=>x!=='--legacy-python');
 await import('./application-legacy.mjs');
}else{
 const position=args.indexOf('--runtime');
 const manifest=position>=0?resolve(args[position+1]||''):fileURLToPath(new URL('../.runtime/local-source.json',import.meta.url));
 const config=JSON.parse(await readFile(manifest,'utf8'));
 if(config.version!==2||config.mode!=='embedded')throw Error('原账号数据尚未完成单进程交接；保留项目与素材。显式旧 Python 兼容须加 --legacy-python。');
 await import('./local-source.mjs');
}
