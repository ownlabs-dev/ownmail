import { request } from '../../shared/api/index.ts'
import { t } from '../../shared/i18n/index.ts'

export type ReportKind = 'crash' | 'panic' | 'error'

// One report as the server would send it (GET /api/settings/error-reports, example).
export type ErrorReport = {
  kind: ReportKind
  type: string
  detail: string
  place: string
  frames: { function: string; file: string; line: number }[] | null
  version: string
  system: string
  // "" before reports are turned on: the id is made then.
  installation: string
}

export type ErrorReportsInfo = {
  // This version can send reports; without, nothing is offered.
  available: boolean
  state: 'on' | 'off' | 'undecided'
  // Turned off when the server was started.
  locked: boolean
  example: ErrorReport | null
}

export const errorReportsKey = ['settings', 'error-reports'] as const

export async function getErrorReports(): Promise<ErrorReportsInfo> {
  return request<ErrorReportsInfo>('/settings/error-reports')
}

export async function setErrorReports(on: boolean): Promise<ErrorReportsInfo> {
  return request<ErrorReportsInfo>('/settings/error-reports', { method: 'PUT', body: { on } })
}

export function kindLabel(kind: ReportKind): string {
  switch (kind) {
    case 'crash':
      return t({ defaultMessage: 'OwnMail stopped unexpectedly', description: 'Kind of an error report' })
    case 'panic':
      return t({ defaultMessage: 'A request failed unexpectedly', description: 'Kind of an error report' })
  }
  return t({ defaultMessage: 'An error was written to the log', description: 'Kind of an error report' })
}

/** The function name without the long module path: "smtpd.(*session).store". */
export function shortFunction(name: string): string {
  return name.slice(name.lastIndexOf('/') + 1)
}

/** The file of a frame without the module path, with its line: "smtpd/session.go:727". */
export function shortFile(file: string, line: number): string {
  const parts = file.split('/')
  return `${parts.slice(-2).join('/')}:${line}`
}
