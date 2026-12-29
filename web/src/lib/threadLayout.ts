export const minThreadWidth = 420;

// Leave room to grab the divider even after reopening on a smaller screen.
// A temporarily narrow room never overwrites the device's preferred width.
export function threadLayout(roomWidth: number, saved: string | null) {
  const full = roomWidth <= 520;
  const max = Math.min(760, roomWidth - 48);
  const preferred = Number(saved);
  const target = Number.isFinite(preferred) && preferred > 0 ? preferred : roomWidth * 0.45;
  const width = full ? roomWidth : Math.min(max, Math.max(minThreadWidth, Math.round(target)));
  return { full, max, width };
}
