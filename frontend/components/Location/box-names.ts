function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/** The number after the highest "<prefix> N" among the existing names, or 1 if there is none. */
export function nextBoxNumber(prefix: string, existing: string[]): number {
  const p = prefix.trim();
  const re = new RegExp(`^${escapeRegExp(p)}\\s*(\\d+)$`, "i");
  let max = 0;
  for (const name of existing) {
    const m = re.exec(name.trim());
    if (m) max = Math.max(max, Number(m[1]));
  }
  return max + 1;
}

/** "<prefix> 01".."<prefix> NN", zero-padded to the widest number (at least two digits) so lists sort right. */
export function boxNames(prefix: string, start: number, count: number): string[] {
  const p = prefix.trim();
  const width = Math.max(2, String(start + count - 1).length);
  return Array.from({ length: count }, (_, i) => {
    const num = String(start + i).padStart(width, "0");
    return p ? `${p} ${num}` : num;
  });
}
