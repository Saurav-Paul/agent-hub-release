import { toast } from "sonner";

// An HTTP phone session may have no Clipboard API. Keep the fallback
// inside the active dialog so its focus trap does not steal the selection.
function copySelection(text: string) {
  const active = document.activeElement;
  const selection = window.getSelection();
  const ranges = selection
    ? Array.from({ length: selection.rangeCount }, (_, i) => selection.getRangeAt(i).cloneRange())
    : [];
  const field = document.createElement("textarea");
  field.readOnly = true;
  field.value = text;
  field.style.cssText = "position:fixed;left:0;top:0;width:1px;height:1px;opacity:0;pointer-events:none";
  (active?.closest('[role="dialog"]') ?? document.body).append(field);
  try {
    field.focus({ preventScroll: true });
    field.select();
    field.setSelectionRange(0, text.length);
    return document.execCommand("copy");
  } finally {
    field.remove();
    if (active instanceof HTMLElement) active.focus({ preventScroll: true });
    selection?.removeAllRanges();
    for (const range of ranges) selection?.addRange(range);
  }
}

export async function copyText(
  text: string,
  success = "Copied",
  options?: Parameters<typeof toast.success>[1],
): Promise<boolean> {
  try {
    if (!text) throw new Error("Nothing to copy");
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      if (!copySelection(text)) throw new Error("Copy failed");
    }
    toast.success(success, options);
    return true;
  } catch {
    toast.error("Couldn’t copy. Select the text and copy it manually.");
    return false;
  }
}
