// Go's filepath.Clean for slash paths, so a folder the server names after cleaning still finds the row typed with extra slashes.
export function cleanPath(path: string) {
  const parts: string[] = []
  for (const part of path.trim().split('/')) {
    if (part === '..') parts.pop()
    else if (part && part !== '.') parts.push(part)
  }
  return (path.trim().startsWith('/') ? '/' : '') + parts.join('/') || '.'
}

// The index of the folder a server error names in quotes, as typed or cleaned, or -1.
export function namedFolder(paths: string[], message: string) {
  return paths.findIndex((path) => path.trim() !== '' && [path.trim(), cleanPath(path)].some((form) => message.includes(JSON.stringify(form))))
}
