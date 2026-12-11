import { lazy } from "react";
import { fileBrowser } from "@platform/fileBrowser";
import { createRoot } from "react-dom/client";
import { CoreWorkspace, configureCorePlatform } from "@fpl/core-ui";
import "@fpl/core-ui/style.css";
const ProductHome = lazy(() => import("@features/video-editor/home/VideoHome"));
configureCorePlatform({
  apiPrefix: "/v1/core",
  routePrefix: "/core",
  csrfCookie: "dsh_video_editor_csrf",
  brandAsset: import.meta.env.VITE_FPL_LOCAL_BRAND === "1"
    ? "/brand/video-editor-mark.png"
    : "/app-icon.svg",
  assetPrefix: "/core-assets",
  localBrand: import.meta.env.VITE_FPL_LOCAL_BRAND === "1",
  product: {
    application: "dsh-video-editor",
    fileBrowser,
    name: "视频剪辑工坊",
    projectsUrl: "/apps/video-editor",
  },
});
createRoot(document.getElementById("root")!).render(
  <CoreWorkspace home={ProductHome} />,
);
