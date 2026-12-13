import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

const tones = {
  neutral: "bg-muted text-muted-foreground",
  ok: "bg-success-muted text-success-text",
  warn: "bg-warning-muted text-warning-text",
  bad: "bg-destructive-muted text-destructive-text",
};

export function Chip({ tone = "neutral", children }: { tone?: keyof typeof tones; children: ReactNode }) {
  return <span className={cn("inline-flex items-center whitespace-nowrap rounded-sm px-1.5 py-0.5 text-[13px] font-medium", tones[tone])}>{children}</span>;
}
