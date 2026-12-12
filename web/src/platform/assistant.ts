/** Request the page-owned assistant without coupling features to the application shell. */
export function openAmadeus(source?: {
  application: string;
  projectId?: string;
  title?: string;
}): Promise<void> {
  // No project draft is uploaded or changed by opening this entry.
  void source;
  window.open("/v1/app/core?target=assistant", "_blank", "noopener,noreferrer");
  return Promise.resolve();
}
