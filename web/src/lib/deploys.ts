/** Whether a deployment marker's link may be followed: http and https only, whatever the server let through. */
export function safeDeployUrl(url: string): string | null {
  return /^https?:\/\//i.test(url) ? url : null
}
