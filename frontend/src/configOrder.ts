// The pointer can be far to either side. Use only its vertical position.
export function dropIndex(centers: number[], y: number, top: number, bottom: number, scrollTop: number) {
  if (!centers.length) return -1
  if (y <= top) return 0
  if (y >= bottom) return centers.length - 1
  const local = y - top + scrollTop
  return centers.reduce((best, center, index) =>
    Math.abs(center - local) < Math.abs(centers[best] - local) ? index : best, 0)
}
