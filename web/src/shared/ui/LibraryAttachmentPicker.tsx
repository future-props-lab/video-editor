import { createLibraryAttachmentPicker } from "@fpl/core-ui/files";
import { fileBrowser } from "@platform/fileBrowser";
import {
  useAccountId,
  useAccountPermission,
} from "@platform/auth/AccountAccess";

export const { LibraryBrowser } = createLibraryAttachmentPicker({
  adapter: fileBrowser,
  useAccountId,
  useCanWrite: () => useAccountPermission("content.write"),
  serviceOrigin: import.meta.env.VITE_API_BASE,
});
