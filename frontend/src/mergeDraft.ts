// Merge only editable fields. A server echo of our own save resolves a conflict.
export function mergeDraft<T extends object>(
  draft: T, previous: T, incoming: T, conflicts: Set<keyof T>,
) {
  for (const key of Object.keys(incoming) as (keyof T)[]) {
    if (draft[key] === previous[key]) draft[key] = incoming[key]
    if (draft[key] === incoming[key]) conflicts.delete(key)
    else if (previous[key] !== incoming[key]) conflicts.add(key)
  }
}
