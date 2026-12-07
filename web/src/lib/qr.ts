/** Turns the QR rows the service sends ('1' = dark) into one SVG path, with the quiet zone a scanner needs. */
export function qrPath(rows: string[], quiet = 4): { size: number; d: string } {
  const size = rows.length + quiet * 2;
  let d = '';
  rows.forEach((row, y) => {
    for (const m of row.matchAll(/1+/g)) d += `M${m.index! + quiet} ${y + quiet}h${m[0].length}v1h-${m[0].length}z`;
  });
  return { size, d };
}
