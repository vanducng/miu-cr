import { create } from "zustand";
import { persist } from "zustand/middleware";

type ShellState = {
  collapsed: boolean;
  toggleCollapsed: () => void;
};

/** The sidebar's collapsed state, kept across visits. */
export const useShell = create<ShellState>()(
  persist((set) => ({ collapsed: false, toggleCollapsed: () => set((s) => ({ collapsed: !s.collapsed })) }), {
    name: "miucr-console-shell",
  }),
);
