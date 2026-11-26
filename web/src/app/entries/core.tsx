import {createRoot} from 'react-dom/client';
import {CoreWorkspace, configureCorePlatform} from '@fpl/core-ui';
import '@fpl/core-ui/style.css';
configureCorePlatform({apiPrefix: '/v1/core', routePrefix: '/core', csrfCookie: 'dsh_video_editor_csrf', brandAsset: '/app-icon.svg', product: {name: '视频剪辑工坊', projectsUrl: '/apps/video-editor'}});
createRoot(document.getElementById('root')!).render(<CoreWorkspace />);
