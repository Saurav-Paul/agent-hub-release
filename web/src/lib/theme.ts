import { useEffect, useState } from "react";

export type Theme = "system" | "light" | "dark";

const media = matchMedia("(prefers-color-scheme: dark)");

function apply(theme: Theme) {
  const dark = theme === "dark" || (theme === "system" && media.matches);
  const root = document.documentElement;
  // Switch without every element animating its colors at once.
  root.classList.add("[&_*]:!transition-none");
  root.classList.toggle("dark", dark);
  requestAnimationFrame(() => root.classList.remove("[&_*]:!transition-none"));
}

export function useTheme(): [Theme, (t: Theme) => void] {
  const [theme, setTheme] = useState<Theme>(() => (localStorage.getItem("theme") as Theme) || "system");
  useEffect(() => {
    apply(theme);
    localStorage.setItem("theme", theme);
    if (theme !== "system") return;
    const onChange = () => apply("system");
    media.addEventListener("change", onChange);
    return () => media.removeEventListener("change", onChange);
  }, [theme]);
  return [theme, setTheme];
}

/** A boolean preference kept in localStorage. */
export function usePref(key: string, initial: boolean): [boolean, (v: boolean) => void] {
  const [v, setV] = useState(() => {
    const s = localStorage.getItem(key);
    return s === null ? initial : s === "1";
  });
  return [
    v,
    (next) => {
      localStorage.setItem(key, next ? "1" : "0");
      setV(next);
    },
  ];
}
