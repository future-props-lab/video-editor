import { Sparkles } from "lucide-react";
import { useAccountPermission } from "./auth/AccountAccess";

export function AmadeusButton({ className }: { className?: string }) {
  const canRead = useAccountPermission("content.read");
  if (!canRead) return null;
  return (
    <button
      type="button"
      className={className}
      aria-label="打开 Core 对话"
      onClick={() => {
        window.open(
          "/v1/app/core?target=assistant",
          "_blank",
          "noopener,noreferrer",
        );
      }}
    >
      <Sparkles size={16} aria-hidden /> Core 助手
    </button>
  );
}
