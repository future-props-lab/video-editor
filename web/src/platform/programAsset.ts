import { workshopAssets } from "@fpl/responsive-image/sources";

export const { programAsset, localBrandEnabled, brandAsset } = workshopAssets(
  "video-editor",
  import.meta.env.BASE_URL,
  import.meta.env.VITE_FPL_LOCAL_BRAND === "1",
);
