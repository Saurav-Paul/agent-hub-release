import { useEffect, useState } from "react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import type { RootContent } from "hast";
import { Images, X } from "lucide-react";
import { toast } from "sonner";
import { api, ApiError } from "../lib/api";

import { imageID, useImageURL, type NoteImage } from "../lib/images";
import { Button } from "../components/ui";
import { Sheet } from "../components/Sheet";

function Thumbnail({ id, alt }: { id: string; alt?: string }) {
  const src = useImageURL("/api/images/" + id);
  return (
    <img className="size-14 rounded-lg bg-bg border border-line object-contain" src={src} alt={alt} loading="lazy" />
  );
}

// Use the Markdown parser's positions, even for nested and repeated images.
// Text that merely looks like a link in a code sample stays put.
function imagesIn(nodes: RootContent[]): RootContent[] {
  return nodes.flatMap((node): RootContent[] => {
    if (node.type !== "element") return [];
    return node.tagName === "img" && imageID(node.properties.src) ? [node] : imagesIn(node.children);
  });
}

export function EditorImages({ source, onRemove }: { source: string; onRemove: (image: NoteImage) => void }) {
  const [open, setOpen] = useState(false);
  if (!source.includes("/api/images/")) return null;
  return (
    <>
      <Button
        size="sm"
        variant="ghost"
        aria-label="Images in this note"
        title="Images in this note"
        onClick={() => setOpen(true)}
      >
        <Images size={15} />
        <span className="hidden @lg:inline">Images</span>
      </Button>
      <Sheet open={open} onClose={() => setOpen(false)} title="Images in this note">
        <div className="divide-y divide-line px-5">
          <ReactMarkdown
            remarkPlugins={[remarkGfm]}
            rehypePlugins={[
              () => (tree) => {
                tree.children = imagesIn(tree.children);
              },
            ]}
            components={{
              img: ({ src, alt, node }) => {
                const id = imageID(src);
                const start = node?.position?.start.offset,
                  end = node?.position?.end.offset;
                if (!id || start == null || end == null) return null;
                return (
                  <div className="flex flex-wrap items-center gap-3 py-3">
                    <Thumbnail id={id} alt={alt} />
                    <span className="min-w-20 flex-1 text-body wrap-anywhere">{alt || "Image"}</span>
                    <Button
                      size="sm"
                      onClick={() => {
                        setOpen(false);
                        onRemove({ id, start, end, alt: alt || "image" });
                      }}
                    >
                      Remove from note
                    </Button>
                  </div>
                );
              },
            }}
          >
            {source}
          </ReactMarkdown>
          <p className="hidden py-4 text-sm text-ink-3 only:block">No embedded images.</p>
        </div>
      </Sheet>
    </>
  );
}

export function RemovedImage({ image, onClose }: { image: NoteImage; onClose: () => void }) {
  const [unused, setUnused] = useState(false);
  const [armed, setArmed] = useState(false);
  const [deleting, setDeleting] = useState(false);
  useEffect(() => {
    let active = true;
    api
      .imageUsage(image.id)
      .then((result) => {
        if (active) setUnused(result.used === false);
      })
      .catch(() => {
        /* Never offer deletion without a confirmed check. */
      });
    return () => {
      active = false;
    };
  }, [image.id]);
  useEffect(() => {
    if (!armed) return;
    const timeout = setTimeout(() => setArmed(false), 4000);
    return () => clearTimeout(timeout);
  }, [armed]);
  const remove = async () => {
    if (!armed) {
      setArmed(true);
      return;
    }
    setDeleting(true);
    try {
      await api.deleteImage(image.id);
      toast("Image deleted");
      onClose();
    } catch (e) {
      if (e instanceof ApiError && (e.status === 409 || e.status === 404)) setUnused(false);
      toast.error(e instanceof Error ? e.message : "Couldn’t delete the image");
      setArmed(false);
      setDeleting(false);
    }
  };
  return (
    <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-line bg-raised px-4 py-2 text-body">
      <span role="status" className="min-w-32 flex-1 wrap-anywhere">
        {armed ? "Permanently delete this image?" : "Removed “" + image.alt + "” from this note."}
      </span>
      {unused && (
        <Button variant="danger" size="sm" disabled={deleting} onClick={remove}>
          {armed ? "Confirm deletion" : "Delete image"}
        </Button>
      )}
      <Button variant="ghost" size="sm" aria-label="Dismiss" onClick={onClose}>
        <X size={14} />
      </Button>
    </div>
  );
}
