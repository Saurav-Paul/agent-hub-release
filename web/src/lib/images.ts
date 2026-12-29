// Pasting and dropping images into notes and room messages: each is kept
// by agent-hub and goes into the text as a Markdown image.
import { toast } from "sonner";
import type { EditorView } from "@uiw/react-codemirror";
import { useEffect, useState } from "react";
import { core, coreFetch, streamURL } from "./core";
import { api } from "./api";

/** The image files in a paste or a drop; none when it holds no image. */
export const imageFiles = (dt: DataTransfer | null): File[] =>
  !dt
    ? []
    : dt.files.length
      ? Array.from(dt.files).filter((f) => f.type.startsWith("image/"))
      : Array.from(dt.items)
          .map((item) => item.getAsFile())
          .filter((f): f is File => !!f?.type.startsWith("image/"));

const asBase64 = (f: Blob) =>
  new Promise<string>((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result).split(",", 2)[1] ?? "");
    r.onerror = () => reject(r.error ?? new Error("the image could not be read"));
    r.readAsDataURL(f);
  });

/** A screenshot's default name says nothing, so it becomes "image". */
const alt = (f: File) => {
  const name = f.name.replace(/\.[a-z0-9]+$/i, "").replace(/[[\]]/g, "");
  return !name || /^image$/i.test(name) ? "image" : name;
};

const maxBytes = 10 * 1024 * 1024;
const tooLarge = "Choose an image up to 10 MB.";

// Most photo pickers supply JPEG. If the original is HEIC, let the
// browser decode it locally and send a JPEG the core can store.
async function imageBlob(file: File): Promise<Blob> {
  if (!/^image\/hei[cf]$/i.test(file.type) && !/\.hei[cf]$/i.test(file.name)) return file;
  const url = URL.createObjectURL(file);
  const image = new Image();
  const canvas = document.createElement("canvas");
  try {
    image.src = url;
    await image.decode();
    const scale = Math.min(1, 3840 / Math.max(image.naturalWidth, image.naturalHeight));
    canvas.width = Math.round(image.naturalWidth * scale);
    canvas.height = Math.round(image.naturalHeight * scale);
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error();
    ctx.drawImage(image, 0, 0, canvas.width, canvas.height);
    return await new Promise<Blob>((resolve, reject) =>
      canvas.toBlob((blob) => (blob ? resolve(blob) : reject()), "image/jpeg", 0.9),
    );
  } catch {
    throw new Error("This browser couldn’t convert the photo. Choose a JPEG or PNG instead.");
  } finally {
    canvas.width = canvas.height = 0;
    URL.revokeObjectURL(url);
  }
}

/** Insert Markdown at the selected range on a line of its own. */
export function insertAt(view: EditorView, from: number, to: number, text: string) {
  if (!view.dom.isConnected) return;
  const len = view.state.doc.length;
  from = Math.min(from, len);
  to = Math.min(Math.max(to, from), len);
  const before = view.state.sliceDoc(Math.max(0, from - 1), from);
  const insert = `${before && before !== "\n" ? "\n" : ""}${text}\n`;
  view.dispatch({ changes: { from, to, insert }, selection: { anchor: from + insert.length } });
  view.focus();
}

/** Uploads the images and returns their Markdown, one per line; empty when
 * an upload failed (it says why). */
export async function uploadImages(files: File[]): Promise<string> {
  const id = toast.loading(files.length === 1 ? "Adding the image…" : `Adding ${files.length} images…`);
  try {
    // Process one at a time to bound memory use on phones and preserve order.
    if (files.some((f) => f.size > maxBytes)) throw new Error(tooLarge);
    const links = [];
    for (const f of files) {
      const blob = await imageBlob(f);
      if (blob.size > maxBytes) throw new Error(tooLarge);
      const { url } = await api.uploadImage(await asBase64(blob));
      links.push(`![${alt(f)}](${url})`);
    }
    toast.dismiss(id);
    return links.join("\n");
  } catch (e) {
    toast.error((e as Error).message, { id });
    return "";
  }
}

/** Paste and drop handlers for a textarea: images go in at the caret. */
export function useImagePaste(
  ref: React.RefObject<HTMLTextAreaElement | null>,
  setText: (f: (t: string) => string) => void,
) {
  const [uploads, setUploads] = useState(0);
  const add = async (files: File[]) => {
    setUploads((n) => n + 1);
    const el = ref.current;
    const at = el?.selectionStart ?? Number.MAX_SAFE_INTEGER;
    const md = await uploadImages(files);
    setUploads((n) => n - 1);
    if (!md || el !== ref.current) return;
    setText((t) => {
      const pos = Math.min(at, t.length);
      const before = t.slice(0, pos);
      const lead = before && !before.endsWith("\n") ? "\n" : "";
      return `${before}${lead}${md}\n${t.slice(pos)}`;
    });
    el?.focus();
  };
  return {
    pending: uploads > 0,
    add,
    onPaste: (e: React.ClipboardEvent<HTMLTextAreaElement>) => {
      const files = imageFiles(e.clipboardData);
      if (!files.length) return;
      e.preventDefault();
      void add(files);
    },
    onDrop: (e: React.DragEvent<HTMLTextAreaElement>) => {
      const files = imageFiles(e.dataTransfer);
      if (!files.length) return;
      e.preventDefault();
      void add(files);
    },
  };
}

// Fetch only validated, core-owned image paths with the bearer header.
export function useImageURL(src: unknown) {
  const path = imageID(src) ? String(src) : "";
  const [loaded, setLoaded] = useState<{ path: string; url: string }>();
  useEffect(() => {
    if (!path || !core.key) return;
    const controller = new AbortController();
    let url = "";
    void coreFetch(path, { signal: controller.signal, redirect: "error" })
      .then(async (res) => {
        if (!res.ok) return;
        const blob = await res.blob();
        if (controller.signal.aborted) return;
        url = URL.createObjectURL(blob);
        setLoaded({ path, url });
      })
      .catch(() => {
        /* The image's alt text remains available. */
      });
    return () => {
      controller.abort();
      if (url) URL.revokeObjectURL(url);
    };
  }, [path]);
  if (!path) return undefined;
  return !core.key ? streamURL(path) : loaded?.path === path ? loaded.url : undefined;
}

export type NoteImage = { id: string; start: number; end: number; alt: string };
export function imageID(src: unknown) {
  return typeof src === "string" ? /^\/api\/images\/([a-zA-Z0-9_-]+\.(?:png|jpg|gif|webp))$/.exec(src)?.[1] : undefined;
}
