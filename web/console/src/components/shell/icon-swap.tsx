import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

const layer = "col-start-1 row-start-1 transition-[opacity,scale,filter] duration-300 ease-console";
const hidden = "opacity-0 scale-25 blur-[4px]";

/** Cross-fades two icons in place: a when on is false, b when it is true. */
export function IconSwap({ on, a, b }: { on: boolean; a: ReactNode; b: ReactNode }) {
  return (
    <span className="grid place-items-center">
      <span className={cn(layer, on && hidden)}>{a}</span>
      <span className={cn(layer, !on && hidden)}>{b}</span>
    </span>
  );
}
