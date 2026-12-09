type DiagnosticFields = Record<string, string | number | boolean | undefined>

export function diagnostic(event: string, fields: DiagnosticFields = {}, isFailure = false) {
  try {
    const record = Object.fromEntries(Object.entries(fields).map(([key, value]) => [
      key, typeof value === 'string' ? value.slice(0, 256) : value,
    ]))
    if (isFailure) {
      // eslint-disable-next-line no-console
      console.error('[aicc]', event, record)
    } else {
      // eslint-disable-next-line no-console
      console.debug('[aicc]', event, record)
    }
  } catch {
    return
  }
}

export function diagnosticRoute(path: string): string {
  return path.split(/[?#]/, 1)[0]
    .split('/')
    .map((segment) => /^[a-z][a-z-]*$/.test(segment) ? segment : segment ? ':id' : '')
    .join('/')
    .slice(0, 256)
}
