/** Only accepted tasks still queued or executing remain active. */
export const isVideoTaskActive = (status: string | undefined): boolean =>
  status === "queued" || status === "running";
