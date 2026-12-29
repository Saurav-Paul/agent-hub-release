import { useFlag } from "../lib/flags";

// Focus mode hides the note list so a note gets the whole window. Shared by
// the list and the note toolbar, and remembered between visits.
export const useFocusMode = () => useFlag("focus");
