// A panel sliding in from the right, for reviewing or editing beside a page.
import type { ReactNode } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { AnimatePresence, motion } from "motion/react";
import { X } from "lucide-react";

export function Sheet({
  open,
  onClose,
  title,
  subtitle,
  width = 560,
  footer,
  children,
}: {
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  subtitle?: ReactNode;
  width?: number;
  footer?: ReactNode;
  children: ReactNode;
}) {
  return (
    <Dialog.Root open={open} onOpenChange={(o) => !o && onClose()}>
      <AnimatePresence>
        {open && (
          <Dialog.Portal forceMount>
            <Dialog.Overlay asChild>
              <motion.div
                className="fixed inset-0 z-40 bg-black/25 dark:bg-black/50"
                initial={{ opacity: 0 }}
                animate={{ opacity: 1 }}
                exit={{ opacity: 0 }}
              />
            </Dialog.Overlay>
            <Dialog.Content asChild aria-describedby={undefined}>
              <motion.div
                initial={{ x: "100%" }}
                animate={{ x: 0 }}
                exit={{ x: "100%" }}
                transition={{ type: "spring", bounce: 0, duration: 0.4 }}
                style={{ width: `min(${width}px, calc(100vw - 16px))` }}
                className="fixed inset-y-2 right-2 z-50 flex flex-col overflow-hidden rounded-2xl bg-panel shadow-float"
              >
                <div className="flex items-start justify-between gap-3 border-b border-line px-6 py-4">
                  <div className="min-w-0">
                    <Dialog.Title className="text-[16px] font-semibold">{title}</Dialog.Title>
                    {subtitle && <div className="mt-0.5 text-meta text-ink-3">{subtitle}</div>}
                  </div>
                  <Dialog.Close
                    aria-label="Close"
                    className="grid size-7 shrink-0 place-items-center rounded-md text-ink-3 hover:bg-hover hover:text-ink touch:size-10"
                  >
                    <X size={16} />
                  </Dialog.Close>
                </div>
                <div className="min-h-0 flex-1 overflow-y-auto">{children}</div>
                {footer && <div className="flex justify-end gap-2 border-t border-line px-6 py-4">{footer}</div>}
              </motion.div>
            </Dialog.Content>
          </Dialog.Portal>
        )}
      </AnimatePresence>
    </Dialog.Root>
  );
}
