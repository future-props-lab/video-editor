import { useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { captureVideoFrame } from "@fpl/frame-export";
import { FrameExportDialog } from "@shared/ui/FrameExportDialog";

function Fixture() {
  const video = useRef<HTMLVideoElement>(null);
  const [ready, setReady] = useState(false);
  const [open, setOpen] = useState(false);
  const [saved, setSaved] = useState("");
  const [hold, setHold] = useState(false);
  return (
    <>
      <input
        type="file"
        onChange={(event) => {
          const file = event.currentTarget.files![0];
          video.current!.src = URL.createObjectURL(file);
        }}
      />
      <video ref={video} muted onLoadedData={() => setReady(true)} />
      <label>
        <input type="checkbox" checked={hold} onChange={() => setHold(!hold)} />
        暂停保存
      </label>
      <button disabled={!ready} onClick={() => setOpen(true)}>
        打开导出
      </button>
      <output data-testid="saved">{saved}</output>
      {open && (
        <FrameExportDialog
          baseName="demo"
          destination="本地测试"
          initialTime={0.25}
          step={0.001}
          maxTime={1.75}
          loadSnapshot={(time, signal) =>
            captureVideoFrame(video.current!, time, signal)
          }
          onSave={async (file) => {
            if (hold) await new Promise<void>(() => {});
            setSaved(file.name + " " + file.type);
          }}
          onClose={() => {
            setOpen(false);
            URL.revokeObjectURL(video.current!.src);
          }}
        />
      )}
    </>
  );
}

createRoot(document.querySelector("#fixture")!).render(<Fixture />);
