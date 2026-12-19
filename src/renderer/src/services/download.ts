/** Has the browser (or Electron) download what connect sends as a file. Its
 * name comes with the answer. */
export function openDownload(url: string): void {
  const link = document.createElement('a')
  link.href = url
  link.download = ''
  document.body.appendChild(link)
  link.click()
  link.remove()
}

/** Hands a file to the browser's (or Electron's) own download, the way a
 * link with `download` does: the only way to save a fetched Blob without a
 * file-system API. */
export function saveBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  link.remove()
  // After the click has handed the file over, not before.
  setTimeout(() => URL.revokeObjectURL(url), 0)
}
