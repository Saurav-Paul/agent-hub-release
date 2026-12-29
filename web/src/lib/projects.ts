import type { ProjectTask, ProjectStatus } from "./api";

export function taskPath(task: Pick<ProjectTask, "id" | "project">) {
  return "/projects/" + encodeURIComponent(task.project) + "?task=" + task.id;
}

// Dates on the board are calendar days, not instants in UTC.
export function dueLabel(value: string) {
  const now = new Date();
  const day = new Date(value + "T12:00:00");
  const today = now.setHours(12, 0, 0, 0);
  const overdue = day.getTime() < today;
  const date = day.toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
    year: day.getFullYear() === now.getFullYear() ? undefined : "numeric",
  });
  return { overdue, label: day.getTime() === today ? "Today" : overdue ? "Overdue · " + date : date };
}

export const statuses = {
  suggested: "Suggested",
  todo: "To do",
  doing: "In progress",
  review: "Review",
  done: "Done",
  dismissed: "Dismissed",
} satisfies Record<ProjectStatus, string>;
