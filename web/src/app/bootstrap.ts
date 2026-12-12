import { startWorkshop } from "@fpl/loading/boot";
import { brandAsset, localBrandEnabled } from "@platform/programAsset";

void startWorkshop({
  icon: localBrandEnabled ? brandAsset : undefined,
  rootPath: "/apps/video-editor",
  loadCore: () => import("./entries/core"),
  loadWorkshop: () => import("./entries/video"),
});
