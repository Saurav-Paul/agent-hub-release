/** Page widths: narrow for settings-like pages, wide for logs and boards. */
export const pageWidth = { narrow: "max-w-[860px]", wide: "max-w-[1080px]" } as const;

/** Scrolling pages, fixed toolbars and the narrower lists beside a document. */
export const pageSpacing = {
  body: "mx-auto w-[calc(100%_-_2rem)] pt-3 pb-16 sm:w-[calc(100%_-_4rem)] sm:pt-8 sm:pb-24",
  toolbar: "border-b border-line px-4 py-3 sm:px-8 sm:pt-8 sm:pb-4",
  pane: "flex flex-col gap-3 border-b border-line px-4 py-3 sm:py-4",
} as const;
