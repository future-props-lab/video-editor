import { createImagePreview } from "@fpl/responsive-image";
import { useApiBlobUrl } from "@platform/api/useApiBlobUrl";
import { LoadingState } from "./LoadingState";
import { ResponsiveImage } from "./ResponsiveImage";

export const ImagePreview = createImagePreview({
  ResponsiveImage,
  LoadingState,
  useApiBlobUrl,
});
