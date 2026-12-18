import { ApiError, NetworkError } from './api'
import type { I18n } from '../i18n/context'

/** A sentence for the user, saying what happened and, when possible, what to do. */
export function errorMessage(error: unknown, t: I18n['t']): string {
  if (error instanceof NetworkError) return t('common.error.network')
  if (error instanceof ApiError) return t('common.error.generic', { message: error.message })
  return t('common.error.title')
}

export function isNotFound(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404
}
