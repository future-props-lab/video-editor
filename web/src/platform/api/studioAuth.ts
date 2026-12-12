import { createWorkshopSessionHeaders } from "@fpl/core-ui/auth";

export {
  AUTH_REQUIRED_EVENT,
  notifyAuthRequired,
  notifyPermissionsChanged,
} from "@fpl/core-ui/auth";

export const APPLICATION_ID = "dsh-video-editor";
export const { getCsrfToken, applySessionHeaders } =
  createWorkshopSessionHeaders({
    application: APPLICATION_ID,
    csrfCookie: "dsh_video_editor_csrf",
  });
