import { useRef } from "react";
import { ImagePlus, Loader2 } from "lucide-react";

/** Keep the native photo library, camera and file choices available on phones. */
export function ImagePicker({
  add,
  pending,
  disabled,
}: {
  add: (files: File[]) => void;
  pending?: boolean;
  disabled?: boolean;
}) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <>
      <input
        ref={input}
        hidden
        type="file"
        accept="image/*"
        multiple
        onChange={(e) => {
          const files = Array.from(e.currentTarget.files ?? []);
          e.currentTarget.value = "";
          if (files.length) add(files);
        }}
      />
      <button
        type="button"
        aria-label={pending ? "Uploading images" : "Attach image"}
        title="Attach image"
        disabled={disabled || pending}
        onClick={() => input.current?.click()}
        className="hidden size-10 shrink-0 place-items-center rounded-lg text-ink-2 hover:bg-hover hover:text-ink disabled:opacity-60 max-sm:grid touch:grid"
      >
        {pending ? <Loader2 className="animate-spin" size={18} /> : <ImagePlus size={19} />}
      </button>
    </>
  );
}
