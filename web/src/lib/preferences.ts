export const durations = [
  { value: "30", label: "30 min" },
  { value: "60", label: "1 h" },
  { value: "240", label: "4 h" },
  { value: "480", label: "8 h" },
  { value: "0", label: "Always" },
] as const;
export function size(n: number) {
  if (n < 1024) return n + " B";
  if (n < 1024 ** 2) return (n / 1024).toFixed(1) + " KiB";
  return n >= 1024 ** 3 ? (n / 1024 ** 3).toFixed(2) + " GiB" : (n / 1024 ** 2).toFixed(1) + " MiB";
}

export const startPages = [
  ["/digest", "Digest"],
  ["/rooms", "Rooms"],
  ["/projects", "Projects"],
  ["/notes", "Notes"],
  ["/agents", "Agents"],
  ["/schedules", "Schedules"],
  ["/system", "System"],
  ["/activity", "Activity"],
] as const;
export function startPage() {
  const url = localStorage.getItem("agent-hub.start");
  return startPages.find(([path]) => path === url)?.[0] ?? "/digest";
}
