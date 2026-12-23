import { applyEdits, format } from 'jsonc-parser'

export function formatJSON(source: string) {
  JSON.parse(source)
  // Change whitespace only. Serializing parsed numbers would round large integers.
  return applyEdits(source, format(source, undefined, { tabSize: 2, insertSpaces: true, eol: '\n' }))
}
