/** Waits belong to one audition and release listeners on completion or stop. */
function waitForAudio(
  audio: HTMLAudioElement,
  event: "loadedmetadata" | "seeked",
  signal: AbortSignal,
  begin: () => void,
  errorMessage: string,
  timeoutMs?: number,
): Promise<void> {
  return new Promise((resolve, reject) => {
    let timer: number | undefined;
    const finish = (error?: unknown) => {
      audio.removeEventListener(event, ready);
      audio.removeEventListener("error", failed);
      signal.removeEventListener("abort", aborted);
      if (timer !== undefined) window.clearTimeout(timer);
      if (error === undefined) resolve();
      else reject(error);
    };
    const ready = () => finish();
    const failed = () => finish(new Error(errorMessage));
    const aborted = () => finish(signal.reason);
    if (signal.aborted) {
      aborted();
      return;
    }
    audio.addEventListener(event, ready, { once: true });
    audio.addEventListener("error", failed, { once: true });
    signal.addEventListener("abort", aborted, { once: true });
    if (timeoutMs !== undefined)
      timer = window.setTimeout(() => finish(new Error("音频定位超时")), timeoutMs);
    try {
      begin();
    } catch (error) {
      finish(error);
    }
  });
}

export function loadAuditionAudio(audio: HTMLAudioElement, signal: AbortSignal) {
  if (audio.readyState >= 1) return Promise.resolve();
  return waitForAudio(audio, "loadedmetadata", signal, () => audio.load(), "音频预听加载失败");
}

export function seekAuditionAudio(audio: HTMLAudioElement, time: number, signal: AbortSignal) {
  if (Math.abs(audio.currentTime - time) < 0.01) return Promise.resolve();
  return waitForAudio(audio, "seeked", signal, () => { audio.currentTime = time; }, "音频预听加载失败", 5000);
}
