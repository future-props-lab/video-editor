import { startBootLoading } from "@fpl/loading/boot";

if (import.meta.env.VITE_FPL_LOCAL_BRAND === "1") {
  const icon = document.querySelector<HTMLLinkElement>('link[rel="icon"]');
  if (icon) icon.href = "/brand/video-editor-mark.png";
}

// Native local login returns to the application origin. Resolve that root to
// this provider's own library before the router mounts.
if (location.pathname === "/") {
  history.replaceState(null, "", "/apps/video-editor" + location.search + location.hash);
}

// Keep refresh feedback independent of React and feature downloads.
const stopBootLoading = startBootLoading();
void (location.pathname.startsWith("/core/") ? import("./entries/core") : import("./entries/video")).then(stopBootLoading).catch(() => {
  stopBootLoading();
  const panel = document.createElement("section");
  panel.setAttribute("role", "alert");
  const message = document.createElement("p");
  message.textContent = "页面资源加载失败，请检查网络后重新加载。";
  const retry = document.createElement("button");
  retry.textContent = "重新加载";
  retry.onclick = () => window.location.reload();
  panel.append(message, retry);
  document.getElementById("root")!.replaceChildren(panel);
});
