import {createRequire} from 'node:module';
import {fileURLToPath,pathToFileURL} from 'node:url';
const root=fileURLToPath(new URL('../',import.meta.url));
const {runLocalSource}=await import(pathToFileURL(createRequire(new URL('../desktop/package.json',import.meta.url)).resolve('@fpl/desktop-runtime/local-source')).href);
await runLocalSource({root,applicationId:'dsh-video-editor',title:'视频剪辑工坊'});
